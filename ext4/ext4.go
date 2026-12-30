package ext4

import (
	"bytes"
	"cmp"
	"io"
	"slices"

	"golang.org/x/xerrors"

	"github.com/masahiro331/go-ext4-filesystem/log"
)

/*
Ext4 Block Layout
+-----------------+------------------+-------------------+---------------------+-------------------+--------------+-------------+------------------+
| Group 0 Padding | ext4 Super Block | Group Descriptors | Reserved GDT Blocks | Data Block Bitmap | inode Bitmap | inode Table	| Data Blocks      |
+-----------------+------------------+-------------------+---------------------+-------------------+--------------+-------------+------------------+
| 1024 bytes      | 1 block	         | many blocks       | many blocks         | 1 block           | 1 block      | many blocks | many more blocks |
+-----------------+------------------+-------------------+---------------------+-------------------+--------------+-------------+------------------+
|*/

const (
	// extentDepthRoot indicates no parent depth to validate against.
	extentDepthRoot = -1
)

var (
	ErrInodeNotFound = xerrors.New("inode not found")
)

func Check(r io.Reader) bool {
	_, err := parseSuperBlock(r)
	return err == nil
}

// maxBlocks is the number of whole blocks the volume holds. Block numbers
// beyond it are rejected before reading, so a corrupt inode cannot make the
// reader jump outside the image.
func (ext4 *FileSystem) maxBlocks() int64 {
	blockSize := ext4.sb.GetBlockSize()
	if blockSize <= 0 || ext4.r == nil {
		return 0
	}
	return ext4.r.Size() / blockSize
}

// checkBlock rejects block numbers outside the volume.
func (ext4 *FileSystem) checkBlock(block int64) error {
	if block < 0 || block > ext4.maxBlocks() {
		return xerrors.Errorf("block %d is outside the volume (%d blocks)", block, ext4.maxBlocks())
	}
	return nil
}

// extentBudget bounds one extent tree walk: at most as many nodes and extents
// as the volume has blocks, and never more than maxExtentNodes.
func (ext4 *FileSystem) extentBudget() int64 {
	budget := ext4.maxBlocks() + 16
	if budget > maxExtentNodes {
		budget = maxExtentNodes
	}
	if budget < 16 {
		budget = 16
	}
	return budget
}

func compareExtentBlock(a, b Extent) int { return cmp.Compare(a.Block, b.Block) }

func (ext4 *FileSystem) Extents(inode *Inode) ([]Extent, error) {
	budget := ext4.extentBudget()
	extents, err := ext4.walkExtents(inode.BlockOrExtents[:], nil, nil, extentDepthRoot, &budget)
	if err != nil {
		return nil, xerrors.Errorf("failed to get extents: %w", err)
	}
	// Extents of a well-formed tree already come in order; sort only if not.
	if !slices.IsSortedFunc(extents, compareExtentBlock) {
		slices.SortFunc(extents, compareExtentBlock)
	}
	return extents, nil
}

// groupDescriptorOffset returns where the descriptor of a block group is.
func (sb *Superblock) groupDescriptorOffset(group int64) int64 {
	size := sb.DescSizeBytes()
	blockSize := sb.GetBlockSize()
	perBlock := blockSize / size
	if meta := group / perBlock; sb.FeatureIncompatMetaBg() && meta >= int64(sb.FirstMetaBg) {
		// Volumes with very many groups (small groups, or hundreds of
		// terabytes): each block of descriptors is in the first of the groups
		// it describes, behind the copy of the super block if there is one.
		first := meta * perBlock
		block := int64(sb.FirstDataBlock) + first*int64(sb.BlockPerGroup)
		if sb.hasSuperblock(first) {
			block++
		}
		return block*blockSize + group%perBlock*size
	}
	return (int64(sb.FirstDataBlock)+1)*blockSize + group*size
}

// hasSuperblock tells whether a block group begins with a copy of the super
// block.
func (sb *Superblock) hasSuperblock(group int64) bool {
	switch {
	case group == 0:
		return true
	case sb.FeatureCompatSparseSuper2():
		return group == int64(sb.BackupBgs[0]) || group == int64(sb.BackupBgs[1])
	case group == 1 || !sb.FeatureRoCompatSparseSuper():
		return true
	}
	for _, n := range []int64{3, 5, 7} {
		p := n
		for p < group {
			p *= n
		}
		if p == group {
			return true
		}
	}
	return false
}

// groupCacheSize is how many group descriptors are kept, by group number.
const groupCacheSize = 256

type cachedGroup struct {
	group int64
	gd    GroupDescriptor
}

// groupDescriptor reads the descriptor of a block group. Only some are kept: a
// volume can have many millions of groups, a crafted one without taking any
// space in the image.
func (ext4 *FileSystem) groupDescriptor(group int64) (*GroupDescriptor, error) {
	if groups := int64(ext4.sb.GetGroupDescriptorTableCount()); group < 0 || group >= groups {
		log.Logger.Debugf("group descriptor %d of %d groups", group, groups)
		return nil, xerrors.Errorf("block group %d is out of range (%d groups)", group, groups)
	}
	slot := &ext4.groups[group%groupCacheSize]
	if c := slot.Load(); c != nil && c.group == group {
		return &c.gd, nil
	}
	size := ext4.sb.DescSizeBytes()
	offset := ext4.sb.groupDescriptorOffset(group)
	if offset < 0 || offset > ext4.r.Size()-size {
		return nil, xerrors.Errorf("group descriptor %d at offset %#x is outside the volume (%d bytes)", group, offset, ext4.r.Size())
	}
	buf := make([]byte, size)
	if n, err := ext4.r.ReadAt(buf, offset); n < len(buf) {
		return nil, xerrors.Errorf("failed to read group descriptor %d: %w", group, err)
	}
	c := &cachedGroup{group: group, gd: parseGroupDescriptor(buf, size == 64)}
	slot.Store(c)
	return &c.gd, nil
}

func (ext4 *FileSystem) getInode(inodeAddress int64) (*Inode, error) {
	if inodeAddress < 1 {
		return nil, xerrors.Errorf("invalid inode number %d: %w", inodeAddress, ErrInodeNotFound)
	}
	if ext4.sb.InodeCount > 0 && inodeAddress > int64(ext4.sb.InodeCount) {
		return nil, xerrors.Errorf("inode %d beyond the %d inodes of the file system: %w",
			inodeAddress, ext4.sb.InodeCount, ErrInodeNotFound)
	}

	if ext4.inodes != nil {
		if in, ok := ext4.inodes.Get(inodeAddress); ok {
			return in, nil
		}
	} else if ext4.cache != nil {
		if c, ok := ext4.cache.Get(inodeCacheKey(inodeAddress)); ok {
			switch i := c.(type) {
			case *Inode:
				return i, nil
			case Inode:
				return &i, nil
			}
		}
	}

	inodePerGroup := int64(ext4.sb.InodePerGroup)
	if inodePerGroup <= 0 {
		return nil, xerrors.Errorf("invalid inodes per group %d", inodePerGroup)
	}
	bgdIndex := (inodeAddress - 1) / inodePerGroup
	bgd, err := ext4.groupDescriptor(bgdIndex)
	if err != nil {
		return nil, xerrors.Errorf("failed to get inode %d: %w", inodeAddress, err)
	}
	index := (inodeAddress - 1) % inodePerGroup

	blockSize := ext4.sb.GetBlockSize()
	if blockSize <= 0 {
		return nil, xerrors.Errorf("invalid block size for log block size %d", ext4.sb.LogBlockSize)
	}
	inodeTable := bgd.GetInodeTableLoc(ext4.sb.FeatureInCompat64bit())
	if inodeTable < 0 || inodeTable > ext4.maxBlocks() {
		return nil, xerrors.Errorf("inode table block %d is outside the volume (%d blocks)", inodeTable, ext4.maxBlocks())
	}

	inodeSize := ext4.sb.EffectiveInodeSize()
	if inodeSize < minInodeSize || inodeSize > inodeMaxSize {
		inodeSize = inodeMaxSize
	}
	// Read only the on-disk inode size; for ext2/ext3 (128 bytes)
	// the remaining bytes stay zero, giving safe defaults for extended fields.
	readSize := inodeMaxSize
	if int64(readSize) > inodeSize {
		readSize = int(inodeSize)
	}
	physicalOffset := inodeTable*blockSize + index*inodeSize
	if physicalOffset < 0 || int64(readSize) > ext4.r.Size()-physicalOffset {
		return nil, xerrors.Errorf("inode %d at offset %#x is outside the volume (%d bytes)",
			inodeAddress, physicalOffset, ext4.r.Size())
	}

	buf := make([]byte, readSize)
	if _, err := ext4.r.ReadAt(buf, physicalOffset); err != nil {
		return nil, xerrors.Errorf("failed to read inode: %w", err)
	}
	inode, err := parseInode(buf)
	if err != nil {
		return nil, xerrors.Errorf("failed to parse inode %d: %w", inodeAddress, err)
	}
	if inode.GetSize() < 0 {
		return nil, xerrors.Errorf("inode %d has an invalid size %d", inodeAddress, inode.GetSize())
	}

	// The cached *Inode is shared and never modified after this point.
	if ext4.inodes != nil {
		ext4.inodes.Add(inodeAddress, &inode)
	} else if ext4.cache != nil {
		ext4.cache.Add(inodeCacheKey(inodeAddress), inode)
	}
	return &inode, nil
}

// extents walks an extent tree. It is the entry point used by the tests; the
// recursion goes through walkExtents and shares one node budget.
func (ext4 *FileSystem) extents(b []byte, extents []Extent, expectedDepth int) ([]Extent, error) {
	budget := ext4.extentBudget()
	return ext4.walkExtents(b, nil, extents, expectedDepth, &budget)
}

// walkExtents parses one extent node and, for internal nodes, its children.
// scratch is reused for every node read, so a deep tree does not allocate one
// block buffer per node.
func (ext4 *FileSystem) walkExtents(b, scratch []byte, extents []Extent, expectedDepth int, budget *int64) ([]Extent, error) {
	extentHeader, err := parseExtentHeader(b)
	if err != nil {
		return nil, xerrors.Errorf("failed to parse extent header: %w", err)
	}

	if extentHeader.Magic != 0xF30A {
		return nil, xerrors.Errorf("invalid extent header magic: %#x", extentHeader.Magic)
	}

	if extentHeader.Depth > maxExtentDepth {
		return nil, xerrors.Errorf("extent tree depth %d exceeds maximum of %d", extentHeader.Depth, maxExtentDepth)
	}

	if expectedDepth >= 0 && int(extentHeader.Depth) != expectedDepth {
		return nil, xerrors.Errorf("extent tree depth %d does not match expected %d", extentHeader.Depth, expectedDepth)
	}

	if extentHeader.Entries > extentHeader.Max {
		return nil, xerrors.Errorf("extent header entries (%d) exceeds max (%d)", extentHeader.Entries, extentHeader.Max)
	}

	bodyEnd := int64(extentHeaderSize) + int64(extentHeader.Entries)*extentEntrySize
	if int64(len(b)) < bodyEnd {
		return nil, xerrors.Errorf("extent node names %d entries, the node holds %d bytes",
			extentHeader.Entries, len(b))
	}

	if *budget--; *budget < 0 {
		return nil, xerrors.New("extent tree larger than the volume")
	}

	if extentHeader.Depth == 0 {
		for entry := uint16(0); entry < extentHeader.Entries; entry++ {
			off := int64(extentHeaderSize) + int64(entry)*extentEntrySize
			extent := parseExtent(b[off:])
			if extent.GetLen() > 0 {
				if err := ext4.checkBlock(extent.offset()); err != nil {
					return nil, err
				}
			}
			extents = append(extents, extent)
			if *budget--; *budget < 0 {
				return nil, xerrors.New("extent tree larger than the volume")
			}
		}
		return extents, nil
	}

	// Collect child node numbers first: the child reads below reuse scratch,
	// which would otherwise overwrite this node while it still needs it.
	children := make([]int64, 0, extentHeader.Entries)
	for i := uint16(0); i < extentHeader.Entries; i++ {
		off := int64(extentHeaderSize) + int64(i)*extentEntrySize
		internal := parseExtentInternal(b[off:])
		child := int64(internal.LeafHigh)<<32 | int64(internal.LeafLow)
		if child <= 0 || child > ext4.maxBlocks() {
			return nil, xerrors.Errorf("extent tree node %d is outside the volume (%d blocks)", child, ext4.maxBlocks())
		}
		children = append(children, child)
	}

	blockSize := ext4.sb.GetBlockSize()
	if scratch == nil || int64(len(scratch)) < blockSize {
		scratch = make([]byte, blockSize)
	}
	for _, child := range children {
		if _, err := ext4.r.ReadAt(scratch, child*blockSize); err != nil {
			return nil, xerrors.Errorf("failed to read extent node %d: %w", child, err)
		}
		extents, err = ext4.walkExtents(scratch[:blockSize], scratch, extents, int(extentHeader.Depth)-1, budget)
		if err != nil {
			return nil, xerrors.Errorf("failed to get extents: %w", err)
		}
	}
	return extents, nil
}

func (e *Extent) offset() int64 {
	return int64(e.StartHi)<<32 | int64(e.StartLo)
}

// readBlock reads exactly size bytes. It is used for the super block, so it
// allocates one buffer and does not copy sector by sector.
func readBlock(r io.Reader, size int64) (*bytes.Buffer, error) {
	if size < 0 || size > 1<<24 {
		return nil, xerrors.Errorf("implausible block read of %d bytes", size)
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, xerrors.Errorf("failed to read block: %w", err)
	}
	return bytes.NewBuffer(buf), nil
}
