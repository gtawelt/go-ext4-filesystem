package ext4

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

// The descriptors of the groups are one table behind the super block; with
// meta_bg each block of them is in the first group it describes.
func TestGroupDescriptorOffset(t *testing.T) {
	const bs = 1024
	sb := Superblock{BlockPerGroup: 256, FirstDataBlock: 1}
	sb.FeatureRoCompat = FEATURE_RO_COMPAT_SPARSE_SUPER
	if got := sb.groupDescriptorOffset(70); got != 2*bs+70*32 {
		t.Errorf("table: %d", got)
	}
	sb.FeatureIncompat = FEATURE_INCOMPAT_META_BG
	for group, want := range map[int64]int64{
		0:           2 * bs,
		31:          2*bs + 31*32,
		32:          (1 + 32*256) * bs, // group 32 has no copy of the super block
		33:          (1+32*256)*bs + 32,
		32 * 100:    (1 + 32*100*256) * bs,
		32*100 + 31: (1+32*100*256)*bs + 31*32,
	} {
		if got := sb.groupDescriptorOffset(group); got != want {
			t.Errorf("meta_bg, group %d: %d, want %d", group, got, want)
		}
	}
	sb.FirstMetaBg = 2 // the first two blocks are still in the table
	if got := sb.groupDescriptorOffset(33); got != 3*bs+32 {
		t.Errorf("before first_meta_bg: %d", got)
	}
	sb.FeatureIncompat |= FEATURE_INCOMPAT_64BIT // 16 descriptors in a block
	sb.FirstMetaBg = 0
	if got := sb.groupDescriptorOffset(17); got != (1+16*256)*bs+64 {
		t.Errorf("64 bit: %d", got)
	}
}

func TestHasSuperblock(t *testing.T) {
	groups := func(sb Superblock) (out []int64) {
		for g := int64(0); g < 60; g++ {
			if sb.hasSuperblock(g) {
				out = append(out, g)
			}
		}
		return out
	}
	same := func(a, b []int64) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	if got := groups(Superblock{FeatureRoCompat: FEATURE_RO_COMPAT_SPARSE_SUPER}); !same(got, []int64{0, 1, 3, 5, 7, 9, 25, 27, 49}) {
		t.Errorf("sparse_super: %v", got)
	}
	if got := groups(Superblock{FeatureCompat: FEATURE_COMPAT_SPARSE_SUPER2, BackupBgs: [2]uint32{1, 58}}); !same(got, []int64{0, 1, 58}) {
		t.Errorf("sparse_super2: %v", got)
	}
	if got := groups(Superblock{}); len(got) != 60 {
		t.Errorf("without sparse_super: %v", got)
	}
}

// putEntry writes one directory entry of size bytes to b.
func putEntry(b []byte, ino uint32, size int, name string) {
	binary.LittleEndian.PutUint32(b, ino)
	binary.LittleEndian.PutUint16(b[4:], uint16(size))
	b[6] = uint8(len(name))
	copy(b[8:], name)
}

// dirVolume returns a volume whose blocks from 1 on are the given directory
// blocks, and an inode of that directory.
func dirVolume(logBlockSize uint32, blocks ...[]byte) (*FileSystem, *Inode) {
	bs := 1024 << logBlockSize
	image := make([]byte, 0, (len(blocks)+1)*bs)
	image = append(image, make([]byte, bs)...)
	for _, b := range blocks {
		image = append(image, b...)
	}
	fsys := testVolume(int64(len(image)), logBlockSize)
	fsys.r = sectionOf(image)
	in := &Inode{Mode: FileTypeDir | 0o755, SizeLo: uint32(len(blocks) * bs), Flags: EXTENTS_FL}
	setTestExtents(in, Extent{Len: uint16(len(blocks)), StartLo: 1})
	return fsys, in
}

func listInode(fsys *FileSystem, in *Inode) ([]string, error) {
	fsys.inodes = newInodeCache(16)
	fsys.inodes.Add(rootInodeNumber, in)
	entries, err := fsys.listEntries(rootInodeNumber)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names, err
}

// With 64 KiB blocks an entry can be as long as the block: 0 or 65535 stand
// for it, as 16 bits do not hold it.
func TestEntryOfWholeBlock(t *testing.T) {
	for _, size := range []int{0, 1<<16 - 1} {
		one, two := make([]byte, 1<<16), make([]byte, 1<<16)
		putEntry(one, 11, size, "one")
		putEntry(two, 12, size, "two")
		fsys, in := dirVolume(6, one, two)
		if names, err := listInode(fsys, in); err != nil || strings.Join(names, " ") != "one two" {
			t.Errorf("length %d: %q, %v", size, names, err)
		}
	}
}

// A damaged directory block hides its own names, not those of the blocks
// behind it.
func TestDamagedDirectoryBlock(t *testing.T) {
	good, bad, last := make([]byte, 4096), make([]byte, 4096), make([]byte, 4096)
	putEntry(good, 11, 4096, "good")
	putEntry(bad, 12, 3, "bad")
	putEntry(last, 13, 4096, "last")
	fsys, in := dirVolume(2, good, bad, last)
	if names, err := listInode(fsys, in); err != nil || strings.Join(names, " ") != "good last" {
		t.Errorf("%q, %v", names, err)
	}
}

func TestDirectoryTooLarge(t *testing.T) {
	defer func(n int) { MaxDirEntries = n }(MaxDirEntries)
	MaxDirEntries = 2
	b := make([]byte, 4096)
	putEntry(b, 11, 16, "a")
	putEntry(b[16:], 11, 16, "b")
	putEntry(b[32:], 0, 4064, "")
	fsys, in := dirVolume(2, b)
	if names, err := listInode(fsys, in); err != nil || len(names) != 2 {
		t.Errorf("at the limit: %q, %v", names, err)
	}
	putEntry(b[32:], 11, 4064, "c")
	fsys, in = dirVolume(2, b)
	if names, err := listInode(fsys, in); err == nil || !strings.Contains(err.Error(), "too large") || len(names) > 0 {
		t.Errorf("above the limit: %q, %v", names, err)
	}

	// More blocks than a directory can have, with and without extents and
	// index: refused before a map of them is made.
	huge := testVolume(1<<20, 2)
	huge.r = sectionOfSize(1 << 45)
	var extents []Extent
	for i := uint32(0); i < 4; i++ {
		extents = append(extents, Extent{Block: i * 32768, Len: 32768, StartLo: 1000 + i*32768})
	}
	ext := &Inode{Mode: FileTypeDir | 0o755, Flags: EXTENTS_FL}
	setTestExtents(ext, extents...)
	if err := huge.checkDirSize(maxDirBlocks + 1); err == nil {
		t.Error("more than maxDirBlocks accepted")
	}
	if _, err := huge.directoryExtents(ext); err != nil {
		t.Errorf("512 MiB of blocks: %v", err)
	}
	huge.sb.LogBlockSize = 6 // the same extents are 8 GiB
	if _, err := huge.directoryExtents(ext); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("8 GiB of blocks: %v", err)
	}
	if _, err := huge.directoryBlockAddresses(&Inode{Mode: FileTypeDir | 0o755, SizeHigh: 2}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("8 GiB without extents: %v", err)
	}
}

// Contents that are not in the blocks of a file are an error, not wrong data.
func TestUnreadableContents(t *testing.T) {
	fsys := testVolume(4096*16, 2)
	for flag, want := range map[uint32]string{INLINE_DATA_FL: "inline_data", ENCRYPT_FL: "encrypted"} {
		for _, more := range []uint32{0, EXTENTS_FL} {
			in := &Inode{Mode: FileTypeRegular | 0o644, SizeLo: 5, Flags: flag | more}
			if _, err := fsys.openInode("f", 12, in, "f"); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("open %#x: %v", in.Flags, err)
			}
			in.Mode = FileTypeSymlink | 0o777
			if _, err := fsys.readLink("l", 12, in, "l"); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("link %#x: %v", in.Flags, err)
			}
		}
	}
	if _, err := listInode(fsys, &Inode{Mode: FileTypeDir | 0o755, SizeLo: 60, Flags: INLINE_DATA_FL}); err == nil || !strings.Contains(err.Error(), "inline_data") {
		t.Errorf("folder: %v", err)
	}
}

func sectionOf(b []byte) *io.SectionReader {
	return io.NewSectionReader(bytes.NewReader(b), 0, int64(len(b)))
}

type zeros struct{}

func (zeros) ReadAt(b []byte, _ int64) (int, error) { clear(b); return len(b), nil }

func sectionOfSize(n int64) *io.SectionReader { return io.NewSectionReader(zeros{}, 0, n) }
