package ext4

import (
	"encoding/binary"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"time"

	"golang.org/x/xerrors"
)

var (
	_ fs.File     = &File{}
	_ fs.FileInfo = &FileInfo{}
	_ fs.DirEntry = dirEntry{}
)

// File is implemented io/fs File interface
type File struct {
	FileInfo
	fs       *FileSystem
	filePath string
	size     int64
	// blockSize is the logical block size of the file system.
	blockSize int64
	// blocks locates the data of a logical block.
	blocks blockSource
	// off is the read position in bytes; every File keeps its own, so Files
	// opened from one FileSystem can be read concurrently.
	off int64
}

// dataTable maps logical blocks to byte offsets. It is used by tests and for
// small, fully resolved maps.
type dataTable map[int64]int64

func (t dataTable) offset(block int64) (int64, bool, error) {
	off, ok := t[block]
	return off, ok, nil
}

// blockSource locates the image bytes of a logical block. present is false for
// sparse holes and unwritten extents, which read as zeros.
type blockSource interface {
	offset(block int64) (off int64, present bool, err error)
}

// extentTable resolves blocks from the sorted extent list of an inode. One
// lookup is a binary search, so a huge file needs no per-block map.
type extentTable struct {
	blockSize int64
	extents   []Extent // sorted by logical block, initialized extents only
}

func (t *extentTable) offset(block int64) (int64, bool, error) {
	i := sort.Search(len(t.extents), func(i int) bool {
		return int64(t.extents[i].Block)+int64(t.extents[i].GetLen()) > block
	})
	if i == len(t.extents) {
		return 0, false, nil
	}
	e := t.extents[i]
	if block < int64(e.Block) {
		return 0, false, nil
	}
	return (e.offset() + block - int64(e.Block)) * t.blockSize, true, nil
}

// errPointerLoop: a pointer block names itself or one above it. Only a crafted
// inode does; its data would be the pointers, read without end.
var errPointerLoop = xerrors.New("indirect block is used twice")

// indirectCacheSize is how many indirect blocks a block-addressed file keeps
// while reading. Sequential reads touch an outer and an inner block.
const indirectCacheSize = 4

// blockAddressSource resolves a block-addressed inode (ext2, ext3, ext4
// without extents) block by block, so memory stays constant instead of one
// map entry per block.
type blockAddressSource struct {
	fs        *FileSystem
	addr      BlockAddressing
	blockSize int64

	cacheAddr [indirectCacheSize]uint32
	cacheData [indirectCacheSize][]byte
	cacheNext int
}

func (s *blockAddressSource) block(blockAddr uint32) ([]byte, error) {
	for i := range s.cacheAddr {
		if s.cacheData[i] != nil && s.cacheAddr[i] == blockAddr {
			return s.cacheData[i], nil
		}
	}
	if err := s.fs.checkBlock(int64(blockAddr)); err != nil {
		return nil, err
	}
	buf := make([]byte, s.blockSize)
	if _, err := s.fs.r.ReadAt(buf, int64(blockAddr)*s.blockSize); err != nil {
		return nil, xerrors.Errorf("failed to read block %d: %w", blockAddr, err)
	}
	s.cacheAddr[s.cacheNext] = blockAddr
	s.cacheData[s.cacheNext] = buf
	s.cacheNext = (s.cacheNext + 1) % indirectCacheSize
	return buf, nil
}

// entry returns one pointer of an indirect block, 0 for a hole or an index
// outside the block.
func (s *blockAddressSource) entry(blockAddr uint32, index int64) (uint32, error) {
	perBlock := s.blockSize / 4
	if blockAddr == 0 || index < 0 || index >= perBlock {
		return 0, nil
	}
	buf, err := s.block(blockAddr)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(buf[index*4:]), nil
}

func (s *blockAddressSource) offset(block int64) (int64, bool, error) {
	direct := int64(len(s.addr.DirectBlock))
	if block < direct {
		addr := s.addr.DirectBlock[block]
		if addr == 0 {
			return 0, false, nil
		}
		return int64(addr) * s.blockSize, true, nil
	}

	perBlock := s.blockSize / 4
	blocksPerDouble := perBlock * perBlock
	block -= direct

	if block < perBlock {
		addr, err := s.entry(s.addr.SingleIndirectBlock, block)
		if err != nil || addr == 0 {
			return 0, false, err
		}
		return int64(addr) * s.blockSize, true, nil
	}
	block -= perBlock

	if block < blocksPerDouble {
		outer, err := s.entry(s.addr.DoubleIndirectBlock, block/perBlock)
		if err != nil || outer == 0 {
			return 0, false, err
		}
		if outer == s.addr.DoubleIndirectBlock {
			return 0, false, errPointerLoop
		}
		addr, err := s.entry(outer, block%perBlock)
		if err != nil || addr == 0 {
			return 0, false, err
		}
		return int64(addr) * s.blockSize, true, nil
	}
	block -= blocksPerDouble

	outer, err := s.entry(s.addr.TripleIndirectBlock, block/(perBlock*perBlock))
	if err != nil || outer == 0 {
		return 0, false, err
	}
	middle, err := s.entry(outer, block/perBlock%perBlock)
	if err != nil || middle == 0 {
		return 0, false, err
	}
	if outer == s.addr.TripleIndirectBlock || middle == outer || middle == s.addr.TripleIndirectBlock {
		return 0, false, errPointerLoop
	}
	addr, err := s.entry(middle, block%perBlock)
	if err != nil || addr == 0 {
		return 0, false, err
	}
	return int64(addr) * s.blockSize, true, nil
}

// listedInode is what a FileInfo keeps of an inode: a folder can have millions
// of them, and the whole inode is ten times as large.
type listedInode struct {
	Mode       uint16
	BlocksHigh uint16
	BlocksLo   uint32
	Flags      uint32
	Mtime      uint32
	Size       int64
}

func newListedInode(i *Inode) *listedInode {
	return &listedInode{Mode: i.Mode, BlocksHigh: i.BlocksHigh, BlocksLo: i.BlocksLo, Flags: i.Flags, Mtime: i.Mtime, Size: i.GetSize()}
}

// FileInfo is implemented io/fs FileInfo interface
type FileInfo struct {
	name  string
	inode *listedInode
	ino   int64
}

// Type dirEntry is implemented io/fs DirEntry interface
type dirEntry struct {
	FileInfo
}

func (d dirEntry) Type() fs.FileMode {
	return d.FileInfo.Mode().Type()
}

func (f FileInfo) IsSymlink() bool {
	return f.Mode()&fs.ModeSymlink != 0
}

func (d dirEntry) Info() (fs.FileInfo, error) { return d.FileInfo, nil }

func (f File) Dir() string {
	dir, _ := filepath.Split(f.filePath)
	return dir
}

func (f File) FilePath() string {
	return f.filePath
}

func (fi FileInfo) Name() string {
	return fi.name
}

func (fi FileInfo) Size() int64 {
	return fi.inode.Size
}

func (fi FileInfo) Mode() fs.FileMode {
	m := fi.inode.Mode
	mode := fs.FileMode(m & 0o777)

	if m&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	if m&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if m&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}

	switch m & FileTypeMask {
	case FileTypeSocket:
		mode |= fs.ModeSocket
	case FileTypeSymlink:
		mode |= fs.ModeSymlink
	case FileTypeRegular:
	case FileTypeBlockDevice:
		mode |= fs.ModeDevice
	case FileTypeDir:
		mode |= fs.ModeDir
	case FileTypeCharDevice:
		mode |= fs.ModeCharDevice | fs.ModeDevice
	case FileTypeFifo:
		mode |= fs.ModeNamedPipe
	default:
		mode |= fs.ModeIrregular
	}

	return mode
}

func (fi FileInfo) ModTime() time.Time {
	return time.Unix(int64(fi.inode.Mtime), 0)
}

func (fi FileInfo) IsDir() bool {
	return fi.inode.Mode&FileTypeMask == FileTypeDir
}

func (fi FileInfo) Sys() interface{} {
	return nil
}

func (f *File) Stat() (fs.FileInfo, error) {
	return &f.FileInfo, nil
}

// Read reads file content directly into p: one ReadAt per block, no
// intermediate buffer and no copy. Holes and unwritten extents read as zeros.
func (f *File) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if f.off >= f.size {
		return 0, io.EOF
	}
	if f.blockSize <= 0 {
		return 0, xerrors.New("file has no block size")
	}

	n := 0
	for n < len(p) && f.off < f.size {
		block := f.off / f.blockSize
		withinBlock := f.off % f.blockSize
		chunk := int64(len(p) - n)
		if rest := f.blockSize - withinBlock; chunk > rest {
			chunk = rest
		}
		if rest := f.size - f.off; chunk > rest {
			chunk = rest
		}
		dst := p[n : n+int(chunk)]

		offset, present, err := f.blocks.offset(block)
		if err != nil {
			return n, xerrors.Errorf("failed to locate block %d: %w", block, err)
		}
		if !present {
			for i := range dst {
				dst[i] = 0
			}
		} else {
			// ReadAt keeps Files of one FileSystem independent: no shared
			// stream offset is touched, so they can be read concurrently.
			rn, err := f.fs.r.ReadAt(dst, offset+withinBlock)
			if rn != len(dst) {
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				return n, xerrors.Errorf("failed to read block %d: read %d of %d bytes: %w", block, rn, len(dst), err)
			}
			// io.ReaderAt may return io.EOF along with a full read at the end.
			if err != nil && err != io.EOF {
				return n, xerrors.Errorf("failed to read block %d: %w", block, err)
			}
		}

		n += int(chunk)
		f.off += chunk
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (f *File) Close() error {
	return nil
}
