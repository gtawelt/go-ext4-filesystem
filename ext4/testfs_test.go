package ext4_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"sync/atomic"
	"testing"

	"github.com/masahiro331/go-ext4-filesystem/ext4"
)

// Synthetic ext4 volumes for the black-box tests and benchmarks. The layout
// is the one mke2fs produces for one block group:
//
//	block 0            super block at offset 1024
//	block 1            group descriptor table
//	block 2..          inode table (256 byte inodes)
//	block 2+..         data blocks
const (
	testBlockSize = 4096
	testInodeSize = 256
)

// dirEnt is a directory entry as written by mkfs: inode number, name and the
// file type stored in the flags byte.
type dirEnt struct {
	inode uint32
	name  string
	typ   uint8
}

type imageBuilder struct {
	img        []byte
	blockSize  int
	inodeCount int
	dataBlock  int
}

func newImageBuilder(inodeCount, blockCount int) *imageBuilder {
	tableBlocks := (inodeCount*testInodeSize + testBlockSize - 1) / testBlockSize
	return &imageBuilder{
		img:        make([]byte, blockCount*testBlockSize),
		blockSize:  testBlockSize,
		inodeCount: inodeCount,
		dataBlock:  2 + tableBlocks,
	}
}

// contig reserves n consecutive data blocks and returns the first one.
func (b *imageBuilder) contig(n int) int {
	first := b.dataBlock
	b.dataBlock += n
	if b.dataBlock*testBlockSize > len(b.img) {
		panic("test image too small")
	}
	return first
}

func (b *imageBuilder) fileBlock(data []byte) int {
	if len(data) > testBlockSize {
		panic("test file does not fit one block")
	}
	blk := b.contig(1)
	copy(b.img[blk*testBlockSize:], data)
	return blk
}

// writeDir writes one block of directory entries. The last record fills the
// block, as mkfs writes it.
func (b *imageBuilder) writeDir(blk int, entries ...dirEnt) {
	buf := b.img[blk*testBlockSize : (blk+1)*testBlockSize]
	off := 0
	for i, e := range entries {
		nameLen := len(e.name)
		recLen := 8 + nameLen
		if recLen%4 != 0 {
			recLen += 4 - recLen%4
		}
		if i == len(entries)-1 {
			recLen = len(buf) - off
		}
		if off+recLen > len(buf) {
			panic("directory entries do not fit one block")
		}
		le := binary.LittleEndian
		le.PutUint32(buf[off:], e.inode)
		le.PutUint16(buf[off+4:], uint16(recLen))
		buf[off+6] = uint8(nameLen)
		buf[off+7] = e.typ
		copy(buf[off+8:], e.name)
		off += recLen
	}
}

func (b *imageBuilder) setInode(ino int, inode *ext4.Inode) {
	if ino < 1 || ino > b.inodeCount {
		panic("inode number outside the test image")
	}
	off := 2*b.blockSize + (ino-1)*testInodeSize
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, inode); err != nil {
		panic(err)
	}
	copy(b.img[off:], buf.Bytes())
}

// extentInode returns an inode whose data is one contiguous run of blocks.
func extentInode(mode uint16, size int64, physical int, blocks uint16) *ext4.Inode {
	in := &ext4.Inode{Mode: mode, SizeLo: uint32(size), Flags: ext4.EXTENTS_FL}
	setExtents(in, ext4.Extent{Block: 0, Len: blocks, StartLo: uint32(physical)})
	return in
}

func setExtents(in *ext4.Inode, extents ...ext4.Extent) {
	var buf bytes.Buffer
	header := ext4.ExtentHeader{Magic: 0xF30A, Entries: uint16(len(extents)), Max: 4}
	binary.Write(&buf, binary.LittleEndian, header) //nolint:errcheck
	for _, e := range extents {
		binary.Write(&buf, binary.LittleEndian, e) //nolint:errcheck
	}
	copy(in.BlockOrExtents[:], buf.Bytes())
}

func symlinkInode(target string) *ext4.Inode {
	in := &ext4.Inode{Mode: 0xA000 | 0o777, SizeLo: uint32(len(target))}
	copy(in.BlockOrExtents[:], target)
	return in
}

func (b *imageBuilder) finish() []byte {
	sb := ext4.Superblock{
		InodeCount:      uint32(b.inodeCount),
		BlockCountLo:    uint32(len(b.img) / b.blockSize),
		FirstDataBlock:  0,
		LogBlockSize:    2, // 4096
		BlockPerGroup:   uint32(len(b.img) / b.blockSize),
		InodePerGroup:   uint32(b.inodeCount),
		Magic:           0xEF53,
		RevLevel:        1,
		InodeSize:       testInodeSize,
		FeatureIncompat: ext4.FEATURE_INCOMPAT_FILETYPE | ext4.FEATURE_INCOMPAT_EXTENTS,
		FeatureRoCompat: ext4.FEATURE_RO_COMPAT_LARGE_FILE,
	}
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, sb); err != nil {
		panic(err)
	}
	if buf.Len() != 1024 {
		panic(fmt.Sprintf("superblock encodes to %d bytes, want 1024", buf.Len()))
	}
	copy(b.img[1024:], buf.Bytes())

	gd := ext4.GroupDescriptor32{InodeTableLo: 2}
	var gdBuf bytes.Buffer
	binary.Write(&gdBuf, binary.LittleEndian, gd) //nolint:errcheck
	copy(b.img[b.blockSize:], gdBuf.Bytes())
	return b.img
}

// standardImage builds a small volume:
//
//	/            . .. file.txt sub link.txt usr lib(-> usr/lib)
//	/sub         . .. deep.txt
//	/usr         . .. lib
//	/usr/lib     . .. x.txt
//	/link.txt    -> file.txt
func standardImage(t testing.TB) []byte {
	t.Helper()

	b := newImageBuilder(16, 32)
	root := b.contig(1)
	b.writeDir(root,
		dirEnt{2, ".", 2},
		dirEnt{2, "..", 2},
		dirEnt{3, "file.txt", 1},
		dirEnt{4, "sub", 2},
		dirEnt{6, "link.txt", 7},
		dirEnt{7, "usr", 2},
		dirEnt{8, "lib", 7},
	)
	sub := b.contig(1)
	b.writeDir(sub,
		dirEnt{4, ".", 2},
		dirEnt{2, "..", 2},
		dirEnt{5, "deep.txt", 1},
	)
	usr := b.contig(1)
	b.writeDir(usr,
		dirEnt{7, ".", 2},
		dirEnt{2, "..", 2},
		dirEnt{9, "lib", 2},
	)
	usrLib := b.contig(1)
	b.writeDir(usrLib,
		dirEnt{9, ".", 2},
		dirEnt{7, "..", 2},
		dirEnt{10, "x.txt", 1},
	)

	hello := []byte("hello ext4")
	deep := []byte("deep content")
	x := []byte("x content")

	b.setInode(2, extentInode(0x4000|0o755, testBlockSize, root, 1))
	b.setInode(3, extentInode(0x8000|0o644, int64(len(hello)), b.fileBlock(hello), 1))
	b.setInode(4, extentInode(0x4000|0o755, testBlockSize, sub, 1))
	b.setInode(5, extentInode(0x8000|0o644, int64(len(deep)), b.fileBlock(deep), 1))
	b.setInode(6, symlinkInode("file.txt"))
	b.setInode(7, extentInode(0x4000|0o755, testBlockSize, usr, 1))
	b.setInode(8, symlinkInode("usr/lib"))
	b.setInode(9, extentInode(0x4000|0o755, testBlockSize, usrLib, 1))
	b.setInode(10, extentInode(0x8000|0o644, int64(len(x)), b.fileBlock(x), 1))
	return b.finish()
}

// largeDirImage builds a volume with files files in one root directory whose
// data is one contiguous run of blocks (one extent).
func largeDirImage(t testing.TB, files int) []byte {
	t.Helper()

	const perBlock = 100
	dirBlocks := (files + perBlock - 1) / perBlock
	if dirBlocks == 0 {
		dirBlocks = 1
	}
	tableBlocks := ((files+3)*testInodeSize + testBlockSize - 1) / testBlockSize
	b := newImageBuilder(files+3, 2+tableBlocks+dirBlocks+files)

	first := b.contig(dirBlocks)
	child := make([]dirEnt, 0, files)
	for i := 0; i < files; i++ {
		child = append(child, dirEnt{uint32(i + 3), fmt.Sprintf("file%05d", i), 1})
	}
	for i := 0; i < dirBlocks; i++ {
		entries := []dirEnt{{2, ".", 2}, {2, "..", 2}}
		end := (i + 1) * perBlock
		if end > len(child) {
			end = len(child)
		}
		if i*perBlock < len(child) {
			entries = append(entries, child[i*perBlock:end]...)
		}
		b.writeDir(first+i, entries...)
	}
	b.setInode(2, extentInode(0x4000|0o755, int64(dirBlocks*testBlockSize), first, uint16(dirBlocks)))

	for i := 0; i < files; i++ {
		content := []byte(fmt.Sprintf("content of file %d", i))
		b.setInode(i+3, extentInode(0x8000|0o644, int64(len(content)), b.fileBlock(content), 1))
	}
	return b.finish()
}

// bigFileImage builds a volume with one file of blocks contiguous blocks.
func bigFileImage(t testing.TB, blocks int) ([]byte, int64) {
	t.Helper()

	b := newImageBuilder(4, 2+1+blocks+1)
	first := b.contig(blocks)
	for i := 0; i < blocks; i++ {
		data := b.img[(first+i)*testBlockSize : (first+i+1)*testBlockSize]
		for j := range data {
			data[j] = byte(first + i)
		}
	}
	root := b.contig(1)
	b.writeDir(root, dirEnt{2, ".", 2}, dirEnt{2, "..", 2}, dirEnt{3, "big.bin", 1})
	b.setInode(2, extentInode(0x4000|0o755, testBlockSize, root, 1))

	size := int64(blocks) * testBlockSize
	inode := &ext4.Inode{Mode: 0x8000 | 0o644, SizeLo: uint32(size), Flags: ext4.EXTENTS_FL}
	setExtents(inode, ext4.Extent{Block: 0, Len: uint16(blocks), StartLo: uint32(first)})
	b.setInode(3, inode)
	return b.finish(), size
}

// countingReaderAt counts the reads that reach the volume, to show that the
// caches answer repeated lookups without touching the image.
type countingReaderAt struct {
	r io.ReaderAt
	n int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	atomic.AddInt64(&c.n, 1)
	return c.r.ReadAt(p, off)
}

func (c *countingReaderAt) Reads() int64 {
	return atomic.LoadInt64(&c.n)
}
