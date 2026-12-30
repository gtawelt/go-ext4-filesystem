package ext4

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

// The parsers read fixed offsets; the structs must describe the on-disk
// layout exactly, or the manual offsets in inode_parse.go silently drift.
func TestOnDiskStructSizes(t *testing.T) {
	tests := []struct {
		name string
		got  int
		want int
	}{
		{"Superblock", binary.Size(Superblock{}), 1024},
		{"Inode", binary.Size(Inode{}), 256},
		{"ExtentHeader", binary.Size(ExtentHeader{}), 12},
		{"Extent", binary.Size(Extent{}), 12},
		{"ExtentInternal", binary.Size(ExtentInternal{}), 12},
		{"BlockAddressing", binary.Size(BlockAddressing{}), 60},
		{"GroupDescriptor32", binary.Size(GroupDescriptor32{}), 32},
		{"GroupDescriptor", binary.Size(GroupDescriptor{}), 64},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s is %d bytes, want %d", tt.name, tt.got, tt.want)
		}
	}
}

// TestParseInodeMatchesBinaryRead keeps the hand-written offsets in step with
// the tagged struct the tests build their images with.
func TestParseInodeMatchesBinaryRead(t *testing.T) {
	buf := make([]byte, inodeMaxSize)
	for i := range buf {
		buf[i] = byte(i*7 + 3)
	}
	var want Inode
	if err := binary.Read(bytes.NewReader(buf), binary.LittleEndian, &want); err != nil {
		t.Fatal(err)
	}
	// parseInode intentionally does not decode the reserved tail.
	want.Reserved = [96]uint8{}
	got, err := parseInode(buf)
	if err != nil {
		t.Fatalf("parseInode: %v", err)
	}
	if got != want {
		t.Fatalf("parseInode disagrees with binary.Read:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseInodeShortBuffer(t *testing.T) {
	if _, err := parseInode(make([]byte, inodeCoreSize-1)); err == nil {
		t.Fatal("parseInode accepted a buffer shorter than the core inode")
	}
	// 128 bytes: the extended fields must stay zero.
	in, err := parseInode(bytes.Repeat([]byte{0xFF}, inodeCoreSize))
	if err != nil {
		t.Fatalf("parseInode: %v", err)
	}
	if in.ExtraIsize != 0 || in.CtimeExtra != 0 || in.Projid != 0 {
		t.Errorf("extended fields of a 128 byte inode are not zero: %+v", in)
	}
}

func TestAppendDirEntriesBounds(t *testing.T) {
	entry := func(inode uint32, name string, nameLen uint8, recLen uint16) []byte {
		size := int(recLen)
		if size < 8 {
			size = 8
		}
		b := make([]byte, size)
		binary.LittleEndian.PutUint32(b[0:], inode)
		binary.LittleEndian.PutUint16(b[4:], recLen)
		b[6] = nameLen
		if 8+len(name) <= len(b) {
			copy(b[8:], name)
		}
		return b
	}

	tests := []struct {
		name string
		data []byte
		want []string
	}{
		{
			name: "valid entries",
			data: append(entry(5, "one", 3, 12), entry(6, "two", 3, 12)...),
			want: []string{"one", "two"},
		},
		{
			name: "zero rec_len ends the block",
			data: append(entry(5, "one", 3, 12), entry(6, "zero", 4, 0)...),
			want: []string{"one"},
		},
		{
			name: "rec_len below the header ends the block",
			data: append(entry(5, "one", 3, 12), entry(6, "bad", 3, 6)...),
			want: []string{"one"},
		},
		{
			name: "rec_len beyond the block ends it",
			data: func() []byte {
				big := entry(6, "far", 3, 12)
				binary.LittleEndian.PutUint16(big[4:], 0xFFFF)
				return append(entry(5, "one", 3, 12), big...)
			}(),
			want: []string{"one"},
		},
		{
			name: "name longer than the record ends the block",
			data: append(entry(5, "one", 3, 12), entry(6, "long", 200, 16)...),
			want: []string{"one"},
		},
		{
			name: "unused inodes are skipped",
			data: append(entry(0, "gone", 4, 12), entry(7, "here", 4, 12)...),
			want: []string{"here"},
		},
		{
			name: "dot entries are skipped",
			data: append(append(entry(2, ".", 1, 12), entry(2, "..", 2, 12)...), entry(9, "file", 4, 12)...),
			want: []string{"file"},
		},
		{
			name: "trailing partial header is ignored",
			data: append(entry(5, "one", 3, 12), 0x01, 0x02, 0x03),
			want: []string{"one"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := appendDirEntries(nil, tt.data)
			if err != nil {
				t.Fatalf("appendDirEntries: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d entries, want %d", len(got), len(tt.want))
			}
			for i := range tt.want {
				if got[i].Name != tt.want[i] {
					t.Errorf("entry %d = %q, want %q", i, got[i].Name, tt.want[i])
				}
			}
		})
	}
}

func TestAppendDirEntriesLimit(t *testing.T) {
	dst := make([]DirectoryEntry2, MaxDirEntries)
	data := make([]byte, 16)
	binary.LittleEndian.PutUint32(data[0:], 5)
	binary.LittleEndian.PutUint16(data[4:], 16)
	data[6] = 3
	copy(data[8:], "one")
	if _, err := appendDirEntries(dst, data); err == nil {
		t.Fatal("appendDirEntries accepted more than MaxDirEntries entries")
	}
}

// testVolume returns a FileSystem whose volume is size bytes of zeros.
func testVolume(size int64, logBlockSize uint32) *FileSystem {
	data := make([]byte, size)
	return &FileSystem{
		r:  io.NewSectionReader(bytes.NewReader(data), 0, size),
		sb: Superblock{LogBlockSize: logBlockSize},
	}
}

func extentNode(depth, max, entries uint16, extents ...[]byte) []byte {
	block := make([]byte, 4096)
	binary.LittleEndian.PutUint16(block[0:], 0xF30A)
	binary.LittleEndian.PutUint16(block[2:], entries)
	binary.LittleEndian.PutUint16(block[4:], max)
	binary.LittleEndian.PutUint16(block[6:], depth)
	for i, e := range extents {
		copy(block[12+12*i:], e)
	}
	return block
}

func leafExtent(block uint32, length uint16, start uint32) []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:], block)
	binary.LittleEndian.PutUint16(b[4:], length)
	binary.LittleEndian.PutUint32(b[8:], start)
	return b
}

func internalExtent(block, child uint32) []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:], block)
	binary.LittleEndian.PutUint32(b[4:], child)
	return b
}

func TestExtentWalkRejectsMalformedTrees(t *testing.T) {
	fsys := testVolume(4096*16, 2)

	tests := []struct {
		name   string
		node   []byte
		errSub string
	}{
		{
			name:   "entries above max",
			node:   extentNode(0, 1, 2, leafExtent(0, 1, 1), leafExtent(1, 1, 2)),
			errSub: "exceeds max",
		},
		{
			name:   "depth above maximum",
			node:   extentNode(6, 1, 1, internalExtent(0, 1)),
			errSub: "exceeds maximum",
		},
		{
			name:   "truncated node",
			node:   extentNode(0, 10, 3, leafExtent(0, 1, 1))[:12+12],
			errSub: "the node holds",
		},
		{
			name:   "bad magic",
			node:   bytes.Repeat([]byte{0}, 64),
			errSub: "magic",
		},
		{
			name:   "child outside the volume",
			node:   extentNode(1, 1, 1, internalExtent(0, 9999)),
			errSub: "outside the volume",
		},
		{
			name:   "leaf outside the volume",
			node:   extentNode(0, 1, 1, leafExtent(0, 1, 9999)),
			errSub: "outside the volume",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := fsys.extents(tt.node, nil, extentDepthRoot)
			if err == nil {
				t.Fatal("extents accepted a malformed tree")
			}
			if !strings.Contains(err.Error(), tt.errSub) {
				t.Errorf("error %q does not mention %q", err, tt.errSub)
			}
		})
	}
}

func TestExtentWalkBudget(t *testing.T) {
	fsys := testVolume(4096*16, 2)
	node := extentNode(0, 10, 5,
		leafExtent(0, 1, 1), leafExtent(1, 1, 2), leafExtent(2, 1, 3),
		leafExtent(3, 1, 4), leafExtent(4, 1, 5))

	budget := int64(3)
	if _, err := fsys.walkExtents(node, nil, nil, extentDepthRoot, &budget); err == nil {
		t.Fatal("walkExtents ignored the node budget")
	} else if !strings.Contains(err.Error(), "larger than the volume") {
		t.Errorf("error %q does not mention the budget", err)
	}
}

func TestGetBlockAddressesRejectsHugeInodes(t *testing.T) {
	fsys := testVolume(4096*64, 2)

	tests := []struct {
		name  string
		inode Inode
	}{
		{"negative size", Inode{SizeHigh: 0xFFFFFFFF, SizeLo: 0xFFFFFFFF}},
		{"size beyond the volume", Inode{SizeHigh: 1 << 20}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.inode.GetBlockAddresses(fsys); err == nil {
				t.Fatal("GetBlockAddresses accepted an implausible size")
			}
		})
	}
}

func TestFileRejectsNegativeSize(t *testing.T) {
	fsys := testVolume(4096*16, 2)
	inode := &Inode{Mode: 0x8000 | 0o644, SizeHigh: 0xFFFFFFFF, SizeLo: 0xFFFFFFFF}
	fi := FileInfo{inode: newListedInode(inode)}

	if _, err := fsys.file(fi, inode, "file"); err == nil {
		t.Error("file() accepted a negative size")
	}
	if _, err := fsys.fileFromBlock(fi, inode, "file"); err == nil {
		t.Error("fileFromBlock() accepted a negative size")
	}
	if _, err := fsys.readLink("link", 12, inode, "link"); err == nil {
		t.Error("readLink() accepted a negative size")
	}
}

// TestFileSizeHigh covers files above 4 GiB: i_size_high must be part of the
// size the reader reports and reads.
func TestFileSizeHigh(t *testing.T) {
	fsys := testVolume(4096*16, 2)
	inode := &Inode{Mode: 0x8000 | 0o644, SizeLo: 100, SizeHigh: 1, Flags: EXTENTS_FL}
	setTestExtents(inode, Extent{Block: 0, Len: 1, StartLo: 1})
	if _, err := fsys.r.ReadAt(make([]byte, 128), 4096); err != nil {
		t.Fatal(err)
	}

	f, err := fsys.openInode("large", 12, inode, "large")
	if err != nil {
		t.Fatalf("file(): %v", err)
	}
	want := int64(1)<<32 + 100
	if f.Size() != want || f.size != want {
		t.Fatalf("size = %d / %d, want %d", f.Size(), f.size, want)
	}
	buf := make([]byte, 4)
	if n, err := f.Read(buf); err != nil || n != 4 {
		t.Fatalf("Read = %d, %v", n, err)
	}
}

func setTestExtents(in *Inode, extents ...Extent) {
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, ExtentHeader{Magic: 0xF30A, Entries: uint16(len(extents)), Max: 4}) //nolint:errcheck
	for _, e := range extents {
		binary.Write(&buf, binary.LittleEndian, e) //nolint:errcheck
	}
	copy(in.BlockOrExtents[:], buf.Bytes())
}

func TestSuperblockValidate(t *testing.T) {
	valid := Superblock{
		InodeCount:     32 * 8192,
		BlockCountLo:   1 << 20,
		FirstDataBlock: 0,
		LogBlockSize:   2,
		BlockPerGroup:  32768,
		InodePerGroup:  8192,
		Magic:          0xEF53,
		RevLevel:       1,
		InodeSize:      256,
	}
	volume := int64(1<<20) * 4096
	if err := valid.validate(volume); err != nil {
		t.Fatalf("valid superblock rejected: %v", err)
	}

	modify := func(f func(sb *Superblock)) Superblock {
		sb := valid
		f(&sb)
		return sb
	}

	tests := []struct {
		name   string
		sb     Superblock
		volume int64
		errSub string
	}{
		{"bad magic", modify(func(sb *Superblock) { sb.Magic = 0 }), volume, "magic"},
		{"block size too large", modify(func(sb *Superblock) { sb.LogBlockSize = maxBlockSizeLog + 1 }), volume, "block size"},
		{"no blocks per group", modify(func(sb *Superblock) { sb.BlockPerGroup = 0 }), volume, "blocks per group"},
		{"no inodes per group", modify(func(sb *Superblock) { sb.InodePerGroup = 0 }), volume, "inodes per group"},
		{"group larger than the bitmap", modify(func(sb *Superblock) { sb.BlockPerGroup = 32769 }), volume, "bitmap"},
		{"inode group larger than the bitmap", modify(func(sb *Superblock) { sb.InodePerGroup = 32769 }), volume, "bitmap"},
		{"inode size too small", modify(func(sb *Superblock) { sb.InodeSize = 64 }), volume, "inode size"},
		{"inode size above the block size", modify(func(sb *Superblock) { sb.InodeSize = 8192 }), volume, "inode size"},
		{"no inodes", modify(func(sb *Superblock) { sb.InodeCount = 0 }), volume, "no inodes"},
		{"no blocks", modify(func(sb *Superblock) { sb.BlockCountLo = 0 }), volume, "names 0 blocks"},
		{"first data block beyond the volume", modify(func(sb *Superblock) { sb.FirstDataBlock = 1 << 20 }), volume, "first data block"},
		{"bigalloc", modify(func(sb *Superblock) { sb.FeatureRoCompat = FEATURE_RO_COMPAT_BIGALLOC }), volume, "bigalloc"},
		{"small groups", modify(func(sb *Superblock) { sb.BlockPerGroup = 255 }), volume, "implausible"},
		{"compression", modify(func(sb *Superblock) { sb.FeatureIncompat = FEATURE_INCOMPAT_COMPRESSION }), volume, "compressed"},
		{"journal device", modify(func(sb *Superblock) { sb.FeatureIncompat = FEATURE_INCOMPAT_JOURNAL_DEV }), volume, "journal"},
		{"more blocks than the volume", valid, 4096, "the volume holds"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.sb.validate(tt.volume)
			if err == nil {
				t.Fatal("validate accepted an implausible superblock")
			}
			if !strings.Contains(err.Error(), tt.errSub) {
				t.Errorf("error %q does not mention %q", err, tt.errSub)
			}
		})
	}
}

func TestGetGroupDescriptorOutsideVolume(t *testing.T) {
	sb := Superblock{
		BlockCountLo:   1 << 20,
		FirstDataBlock: 0,
		LogBlockSize:   2,
		BlockPerGroup:  32768,
		InodePerGroup:  8192,
		Magic:          0xEF53,
		RevLevel:       1,
		InodeSize:      256,
	}
	fsys := &FileSystem{sb: sb, r: io.NewSectionReader(bytes.NewReader(make([]byte, 4096)), 0, 4096)}
	if _, err := fsys.groupDescriptor(0); err == nil || !strings.Contains(err.Error(), "outside the volume") {
		t.Fatalf("groupDescriptor outside the volume: %v", err)
	}
	if _, err := fsys.groupDescriptor(32); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("groupDescriptor of a group that does not exist: %v", err)
	}
}

func TestReadBlockBounds(t *testing.T) {
	if _, err := readBlock(bytes.NewReader(make([]byte, 8)), 1<<25); err == nil {
		t.Error("readBlock accepted an implausible size")
	}
	if _, err := readBlock(bytes.NewReader(make([]byte, 8)), 1024); err == nil {
		t.Error("readBlock ignored a short read")
	}
}

func TestDirExtentsUsedTwice(t *testing.T) {
	ext := func(block uint32, length uint16, start uint32) Extent {
		return Extent{Block: block, Len: length, StartLo: start}
	}
	if err := checkDirExtents([]Extent{ext(0, 2, 20), ext(2, 1, 10), ext(3, 5, 11), ext(8, 0, 12)}); err != nil {
		t.Errorf("extents side by side: %v", err)
	}
	for name, extents := range map[string][]Extent{
		"same block": {ext(0, 1, 10), ext(1, 1, 10)},
		"overlap":    {ext(0, 1, 13), ext(1, 4, 10)},
	} {
		if err := checkDirExtents(extents); err == nil || !strings.Contains(err.Error(), "used twice") {
			t.Errorf("%s: %v", name, err)
		}
	}
	seen := dirBlocks{}
	if err := seen.use(4096); err != nil {
		t.Fatal(err)
	}
	if err := seen.use(4096); err == nil {
		t.Error("a block of a directory was read twice")
	}
}

func TestPointerBlockOfItself(t *testing.T) {
	fsys := testVolume(1<<20, 0) // blocks of 1 KiB
	image := make([]byte, 1<<20)
	const ptr = 100
	for i := 0; i < 1024; i += 4 {
		binary.LittleEndian.PutUint32(image[ptr*1024+i:], ptr)
	}
	fsys.r = io.NewSectionReader(bytes.NewReader(image), 0, int64(len(image)))
	const perBlock = 256
	for name, c := range map[string]struct {
		addr  BlockAddressing
		block int64
	}{
		"double": {BlockAddressing{DoubleIndirectBlock: ptr}, 12 + perBlock},
		"triple": {BlockAddressing{TripleIndirectBlock: ptr}, 12 + perBlock + perBlock*perBlock},
	} {
		src := &blockAddressSource{fs: fsys, addr: c.addr, blockSize: 1024}
		if _, _, err := src.offset(c.block); err != errPointerLoop {
			t.Errorf("%s: %v", name, err)
		}
	}
}
