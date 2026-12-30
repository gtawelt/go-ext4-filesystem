package ext4

import (
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync/atomic"

	"golang.org/x/xerrors"
)

var (
	_ fs.FS        = &FileSystem{}
	_ fs.ReadDirFS = &FileSystem{}
	_ fs.StatFS    = &FileSystem{}
)

// MaxDirEntries bounds the names of one folder: a crafted one can hold
// hundreds of millions in blocks that take no space in the image. A folder
// beyond it is an error, never a shorter listing.
var MaxDirEntries = 4 << 20 // a variable for tests

// maxDirReadChunk bounds one directory read. A directory extent counts up to
// 32768 blocks (128 MiB with 4 KiB blocks); reading it in chunks keeps the
// memory footprint small.
const maxDirReadChunk = 1 << 20

// FileSystem is implemented io/fs interface
type FileSystem struct {
	r *io.SectionReader

	sb Superblock
	// groups holds the group descriptors read last (see groupDescriptor).
	groups [groupCacheSize]atomic.Pointer[cachedGroup]

	// cache stores parsed inodes; nil disables caching (see getInode).
	cache Cache[string, any]
	// inodes is the default cache, used when the caller passed none.
	inodes *inodeCache
	// dirs caches parsed directory listings; nil disables caching.
	dirs *dirCache
}

func readPadding(r io.Reader) error {
	_, err := readBlock(r, GroupZeroPadding)
	if err != nil {
		return err
	}
	return nil
}

func parseSuperBlock(r io.Reader) (Superblock, error) {
	err := readPadding(r)
	if err != nil {
		return Superblock{}, xerrors.Errorf("failed to seek padding: %w", err)
	}
	b, err := readBlock(r, 1024)
	if err != nil {
		return Superblock{}, xerrors.Errorf("failed to read super block: %w", err)
	}
	var sb Superblock
	if err := binary.Read(b, binary.LittleEndian, &sb); err != nil {
		return Superblock{}, xerrors.Errorf("failed to binary read super block: %w", err)
	}
	if sb.Magic != 0xEF53 {
		return Superblock{}, xerrors.New("unsupported block")
	}
	if sb.BlockPerGroup == 0 || sb.InodePerGroup == 0 {
		return Superblock{}, xerrors.Errorf("invalid super block: blocks per group %d, inodes per group %d",
			sb.BlockPerGroup, sb.InodePerGroup)
	}
	return sb, nil
}

// NewFS is created io/fs.FS for ext4 filesystem
func NewFS(r io.SectionReader, cache Cache[string, any]) (*FileSystem, error) {
	sb, err := parseSuperBlock(&r)
	if err != nil {
		return nil, xerrors.Errorf("failed to parse super block: %w", err)
	}
	if err := sb.validate(r.Size()); err != nil {
		return nil, xerrors.Errorf("invalid super block: %w", err)
	}

	numBlockGroups := int64(sb.GetGroupDescriptorTableCount())
	numBlockGroups2 := (int64(sb.InodeCount) + int64(sb.InodePerGroup) - 1) / int64(sb.InodePerGroup)
	if numBlockGroups != numBlockGroups2 {
		return nil, xerrors.Errorf("Block/inode mismatch: %d %d %d", sb.GetBlockCount(), numBlockGroups, numBlockGroups2)
	}

	var inodes *inodeCache
	if cache == nil {
		inodes = newInodeCache(defaultInodeCacheSize)
	}
	fs := &FileSystem{
		inodes: inodes,
		r:      &r,
		sb:     sb,
		cache:  cache,
		dirs:   newDirCache(defaultDirCacheEntries),
	}
	return fs, nil
}

func (ext4 *FileSystem) ReadDir(name string) ([]fs.DirEntry, error) {
	const op = "read directory"

	dirEntries, err := ext4.readDir(name)
	if err != nil {
		return nil, ext4.wrapError(op, name, err)
	}
	return dirEntries, nil
}

func (ext4 *FileSystem) readDir(name string) ([]fs.DirEntry, error) {
	ino, inode, err := ext4.walk(name, 0)
	if err != nil {
		return nil, err
	}
	if inode == nil || !inode.IsDir() {
		return nil, xerrors.Errorf("%s is file, directory: %w", name, fs.ErrNotExist)
	}

	entries, err := ext4.dirEntries(ino)
	if err != nil {
		return nil, xerrors.Errorf("failed to list file infos: %w", err)
	}

	// One backing array for all entries: a single allocation instead of one
	// per boxed dirEntry.
	slab := make([]dirEntry, 0, len(entries))
	dirEntries := make([]fs.DirEntry, 0, len(entries))
	// The names of one inode (hard links) share it.
	inodes := make(map[uint32]*listedInode)
	for _, entry := range entries {
		if entry.Name == "." || entry.Name == ".." {
			continue
		}
		entryInode := inodes[entry.Inode]
		if entryInode == nil {
			full, err := ext4.getInode(int64(entry.Inode))
			if err != nil {
				return nil, xerrors.Errorf("failed to get inode(%d): %w", entry.Inode, err)
			}
			entryInode = newListedInode(full)
			inodes[entry.Inode] = entryInode
		}
		slab = append(slab, dirEntry{
			FileInfo{
				name:  entry.Name,
				ino:   int64(entry.Inode),
				inode: entryInode,
			},
		})
		dirEntries = append(dirEntries, &slab[len(slab)-1])
	}
	return dirEntries, nil
}

// dirEntries returns the entries of a directory inode, from the cache when
// possible. Open, Stat and ReadDir of entries in one directory then share a
// single listing.
func (ext4 *FileSystem) dirEntries(ino int64) ([]DirectoryEntry2, error) {
	if ext4.dirs != nil {
		if entries, ok := ext4.dirs.Get(ino); ok {
			return entries, nil
		}
	}
	entries, err := ext4.listEntries(ino)
	if err != nil {
		return nil, err
	}
	if ext4.dirs != nil && len(entries) > 0 {
		ext4.dirs.Add(ino, entries)
	}
	return entries, nil
}

// lookup finds the inode number of one name inside directory ino. It only
// reads the directory entries, not the inode of every entry.
func (ext4 *FileSystem) lookup(dirIno int64, name string) (int64, error) {
	if name == "" {
		return 0, fs.ErrNotExist
	}
	entries, err := ext4.dirEntries(dirIno)
	if err != nil {
		return 0, xerrors.Errorf("failed to get directory entries: %w", err)
	}
	var ino int64
	for _, entry := range entries {
		if entry.Name == name {
			ino = int64(entry.Inode)
		}
	}
	if ino == 0 {
		return 0, fs.ErrNotExist
	}
	return ino, nil
}

// walk resolves a path inside the file system and follows symbolic links,
// including links on intermediate path components (as /bin -> usr/bin).
func (ext4 *FileSystem) walk(name string, depth int) (int64, *Inode, error) {
	cleaned := path.Clean("/" + name)
	rel := strings.TrimPrefix(cleaned, "/")

	cur := int64(rootInodeNumber)
	inode, err := ext4.getInode(cur)
	if err != nil {
		return 0, nil, xerrors.Errorf("failed to parse root inode: %w", err)
	}
	if rel == "" || rel == "." {
		return cur, inode, nil
	}

	// rel is clean (no empty, "." or ".." parts), so it is walked in place
	// without splitting it into a slice.
	for pos := 0; pos < len(rel); {
		end := strings.IndexByte(rel[pos:], '/')
		last := end < 0
		if last {
			end = len(rel)
		} else {
			end += pos
		}
		part := rel[pos:end]
		before := ""
		if pos > 0 {
			before = rel[:pos-1]
		}
		rest := ""
		if !last {
			rest = rel[end+1:]
		}
		pos = end + 1

		ino, err := ext4.lookup(cur, part)
		if err != nil {
			return 0, nil, err
		}
		child, err := ext4.getInode(ino)
		if err != nil {
			return 0, nil, xerrors.Errorf("failed to get inode(%d): %w", ino, err)
		}

		if child.IsSymlink() {
			if depth >= maxSymlinkDepth {
				return 0, nil, xerrors.New("too many levels of symbolic links")
			}
			target, err := ext4.readLink(part, ino, child, name)
			if err != nil {
				return 0, nil, xerrors.Errorf("failed to read link: %w", err)
			}
			var next string
			if path.IsAbs(target) {
				next = path.Join("/", target, rest)
			} else {
				next = path.Join("/", before, target, rest)
			}
			return ext4.walk(next, depth+1)
		}
		if !last && !child.IsDir() {
			return 0, nil, xerrors.Errorf("%s is file, directory: %w", part, fs.ErrNotExist)
		}
		cur, inode = ino, child
	}
	return cur, inode, nil
}

// appendDirEntries parses the directory entries of one block into dst. A
// malformed record ends the block (like a corrupt tail), but nothing is read
// beyond the block.
func appendDirEntries(dst []DirectoryEntry2, data []byte) ([]DirectoryEntry2, error) {
	le := binary.LittleEndian
	for off := 0; off+dirEntryHeaderLen <= len(data); {
		inode := le.Uint32(data[off:])
		recLenRaw := le.Uint16(data[off+4:])
		recLen := int(recLenRaw)
		nameLenRaw := data[off+6]
		nameLen := int(nameLenRaw)
		flags := data[off+7]
		if len(data) == 1<<16 && (recLen == 0 || recLen == 1<<16-1) {
			recLen = len(data) // which 16 bits do not hold
		}
		if recLen < dirEntryHeaderLen || recLen > len(data)-off {
			break
		}
		if nameLen > recLen-dirEntryHeaderLen {
			break
		}

		// inode == 0 means the entry is unused (deleted or padding such as
		// the checksum tail).
		if inode != 0 && nameLen > 0 {
			name := string(data[off+dirEntryHeaderLen : off+dirEntryHeaderLen+nameLen])
			if name != "." && name != ".." {
				if len(dst) >= MaxDirEntries {
					return nil, xerrors.Errorf("directory too large: more than %d entries", MaxDirEntries)
				}
				dst = append(dst, DirectoryEntry2{
					Inode:   inode,
					RecLen:  recLenRaw,
					NameLen: nameLenRaw,
					Flags:   flags,
					Name:    name,
				})
			}
		}
		off += recLen
	}
	return dst, nil
}

func extractDirectoryEntries(directoryReader *bytes.Buffer) ([]DirectoryEntry2, error) {
	dirEntries, err := appendDirEntries(nil, directoryReader.Bytes())
	if err != nil {
		return nil, err
	}
	directoryReader.Next(directoryReader.Len())
	return dirEntries, nil
}

// checkDirSize refuses a directory of more blocks than maxDirBlocks or
// maxDirBytes allow, before anything is allocated for them.
func (ext4 *FileSystem) checkDirSize(blocks int64) error {
	if blocks > maxDirBlocks || blocks > maxDirBytes/ext4.sb.GetBlockSize() {
		return xerrors.Errorf("directory too large: %d blocks", blocks)
	}
	return nil
}

// directoryExtents returns the extents of a directory, none of which share
// blocks of the disk.
func (ext4 *FileSystem) directoryExtents(inode *Inode) ([]Extent, error) {
	extents, err := ext4.Extents(inode)
	if err != nil {
		return nil, xerrors.Errorf("failed to get extents: %w", err)
	}
	if err := checkDirExtents(extents); err != nil {
		return nil, err
	}
	blocks := int64(0)
	for i := range extents {
		blocks += int64(extents[i].GetLen())
	}
	if err := ext4.checkDirSize(blocks); err != nil {
		return nil, err
	}
	return extents, nil
}

// directoryBlockAddresses returns the blocks of a directory without extents.
func (ext4 *FileSystem) directoryBlockAddresses(inode *Inode) ([]uint32, error) {
	if err := ext4.checkDirSize(inode.GetSize() / ext4.sb.GetBlockSize()); err != nil {
		return nil, err
	}
	addresses, err := inode.GetBlockAddresses(ext4)
	if err != nil {
		return nil, xerrors.Errorf("failed to get block addresses: %w", err)
	}
	return addresses, nil
}

// buildDirectoryBlockMap builds a mapping from logical directory block numbers
// to physical byte offsets for the given inode.
func (ext4 *FileSystem) buildDirectoryBlockMap(inode *Inode) (map[uint32]int64, error) {
	blockSize := ext4.sb.GetBlockSize()
	m := make(map[uint32]int64)

	if inode.UsesExtents() {
		extents, err := ext4.directoryExtents(inode)
		if err != nil {
			return nil, err
		}
		for _, e := range extents {
			if e.IsUninitialized() {
				return nil, xerrors.Errorf("failed to build directory block map: uninitialized extent at logical block %d", e.Block)
			}
			if e.offset() < 0 || e.offset() > ext4.maxBlocks() {
				return nil, xerrors.Errorf("directory extent at block %d is outside the volume", e.offset())
			}
			for i := uint32(0); i < uint32(e.GetLen()); i++ {
				if int64(len(m)) >= ext4.maxBlocks()+1 {
					return nil, xerrors.New("directory block map larger than the volume")
				}
				m[e.Block+i] = (e.offset() + int64(i)) * blockSize
			}
		}
	} else {
		blockAddresses, err := ext4.directoryBlockAddresses(inode)
		if err != nil {
			return nil, err
		}
		for i, addr := range blockAddresses {
			if addr == 0 {
				continue
			}
			m[uint32(i)] = int64(addr) * blockSize
		}
	}

	return m, nil
}

// readLogicalBlock reads a single logical block using a pre-built block map.
func (ext4 *FileSystem) readLogicalBlock(blockMap map[uint32]int64, seen dirBlocks, logicalBlock uint32) ([]byte, error) {
	offset, ok := blockMap[logicalBlock]
	if !ok {
		return nil, xerrors.Errorf("logical block %d not found in block map", logicalBlock)
	}
	if err := seen.use(offset); err != nil {
		return nil, err
	}

	buf := make([]byte, ext4.sb.GetBlockSize())
	_, err := ext4.r.ReadAt(buf, offset)
	if err != nil {
		return nil, xerrors.Errorf("failed to read block at offset %#x: %w", offset, err)
	}
	return buf, nil
}

// dirBlocks notes which blocks of the disk a directory listing has read. A
// real directory names each block once; a crafted one can name the same empty
// block again and again, and reading them all would never end.
type dirBlocks map[int64]struct{}

func (d dirBlocks) use(offset int64) error {
	if _, ok := d[offset]; ok {
		return xerrors.Errorf("directory block at offset %#x is used twice", offset)
	}
	d[offset] = struct{}{}
	return nil
}

// checkDirExtents refuses extents of a directory that share blocks of the
// disk, by their ranges and so without a note per block.
func checkDirExtents(extents []Extent) error {
	if len(extents) < 2 {
		return nil
	}
	byStart := append([]Extent(nil), extents...)
	sort.Slice(byStart, func(i, j int) bool { return byStart[i].offset() < byStart[j].offset() })
	end := int64(0)
	for i := range byStart {
		e := &byStart[i]
		if e.GetLen() == 0 {
			continue
		}
		if e.offset() < end {
			return xerrors.Errorf("directory block %d is used twice", e.offset())
		}
		end = e.offset() + int64(e.GetLen())
	}
	return nil
}

// parseDxBlockNumbers extracts logical block numbers from dx_entry data.
// data starts right after the DxCountLimit (at the block field of the header entry).
func parseDxBlockNumbers(data []byte, count uint16) []uint32 {
	blocks := make([]uint32, 0, count)

	if count == 0 {
		return blocks
	}

	// Header entry: only the block field (4 bytes, no hash)
	if len(data) < 4 {
		return blocks
	}
	blocks = append(blocks, binary.LittleEndian.Uint32(data[:4]))

	// Remaining entries: each 8 bytes (hash:4 + block:4)
	for i := uint16(1); i < count; i++ {
		off := int(4 + (i-1)*8)
		if off+8 > len(data) {
			break
		}
		blocks = append(blocks, binary.LittleEndian.Uint32(data[off+4:off+8]))
	}

	return blocks
}

// collectLeafBlocks recursively traverses HTree internal nodes to collect
// all leaf block numbers.
func (ext4 *FileSystem) collectLeafBlocks(blockMap map[uint32]int64, seen dirBlocks, nodeBlocks []uint32, remainingDepth uint8, budget *int64) ([]uint32, error) {
	if remainingDepth == 0 {
		return nodeBlocks, nil
	}

	var leafBlocks []uint32
	for _, nodeBlock := range nodeBlocks {
		if *budget--; *budget < 0 {
			return nil, xerrors.New("htree larger than the volume")
		}
		data, err := ext4.readLogicalBlock(blockMap, seen, nodeBlock)
		if err != nil {
			return nil, xerrors.Errorf("failed to read internal node block %d: %w", nodeBlock, err)
		}

		// Internal node layout:
		// 0x00-0x07: fake dirent (8 bytes)
		// 0x08-0x0B: DxCountLimit (4 bytes)
		// 0x0C+: dx_entry data (block0 + remaining entries)
		if len(data) < 0x0C {
			return nil, xerrors.New("htree internal node block too small")
		}

		var cl DxCountLimit
		if err := binary.Read(bytes.NewReader(data[0x08:0x0C]), binary.LittleEndian, &cl); err != nil {
			return nil, xerrors.Errorf("failed to parse dx_countlimit in internal node: %w", err)
		}
		if cl.Count > cl.Limit {
			return nil, xerrors.Errorf("htree internal node: count (%d) exceeds limit (%d)", cl.Count, cl.Limit)
		}

		childBlocks := parseDxBlockNumbers(data[0x0C:], cl.Count)

		leaves, err := ext4.collectLeafBlocks(blockMap, seen, childBlocks, remainingDepth-1, budget)
		if err != nil {
			return nil, err
		}
		if err := ext4.checkDirSize(int64(len(leafBlocks) + len(leaves))); err != nil {
			return nil, err
		}
		leafBlocks = append(leafBlocks, leaves...)
	}

	return leafBlocks, nil
}

// listEntriesHTree reads all directory entries from an HTree-indexed directory
// by traversing the hash tree structure and reading only leaf blocks.
func (ext4 *FileSystem) listEntriesHTree(inode *Inode) ([]DirectoryEntry2, error) {
	blockMap, err := ext4.buildDirectoryBlockMap(inode)
	if err != nil {
		return nil, xerrors.Errorf("failed to build block map: %w", err)
	}

	seen := dirBlocks{}

	// Read root block (logical block 0)
	rootData, err := ext4.readLogicalBlock(blockMap, seen, 0)
	if err != nil {
		return nil, xerrors.Errorf("failed to read htree root block: %w", err)
	}

	// Root block layout:
	// 0x00-0x0B: dot entry (12 bytes)
	// 0x0C-0x17: dotdot entry (12 bytes)
	// 0x18-0x1F: DxRootInfo (8 bytes)
	// 0x20-0x23: DxCountLimit (4 bytes)
	// 0x24+: dx_entry data (block0 + remaining entries)
	if len(rootData) < 0x24 {
		return nil, xerrors.New("htree root block too small")
	}

	var rootInfo DxRootInfo
	if err := binary.Read(bytes.NewReader(rootData[0x18:0x20]), binary.LittleEndian, &rootInfo); err != nil {
		return nil, xerrors.Errorf("failed to parse dx_root_info: %w", err)
	}
	maxLevels := uint8(2)
	if ext4.sb.FeatureIncompatLargedir() {
		maxLevels = 3
	}
	if rootInfo.IndirectLevels > maxLevels {
		return nil, xerrors.Errorf("htree indirect_levels (%d) exceeds maximum (%d)", rootInfo.IndirectLevels, maxLevels)
	}

	var cl DxCountLimit
	if err := binary.Read(bytes.NewReader(rootData[0x20:0x24]), binary.LittleEndian, &cl); err != nil {
		return nil, xerrors.Errorf("failed to parse dx_countlimit: %w", err)
	}
	if cl.Count > cl.Limit {
		return nil, xerrors.Errorf("htree root: count (%d) exceeds limit (%d)", cl.Count, cl.Limit)
	}

	// Collect block numbers from root dx_entries
	rootBlocks := parseDxBlockNumbers(rootData[0x24:], cl.Count)

	// Traverse tree to collect all leaf block numbers
	budget := ext4.extentBudget()
	leafBlocks, err := ext4.collectLeafBlocks(blockMap, seen, rootBlocks, rootInfo.IndirectLevels, &budget)
	if err != nil {
		return nil, xerrors.Errorf("failed to collect htree leaf blocks: %w", err)
	}

	// Read directory entries from each leaf block
	var entries []DirectoryEntry2
	for _, logBlock := range leafBlocks {
		data, err := ext4.readLogicalBlock(blockMap, seen, logBlock)
		if err != nil {
			return nil, xerrors.Errorf("failed to read leaf block %d: %w", logBlock, err)
		}

		entries, err = appendDirEntries(entries, data)
		if err != nil {
			return nil, xerrors.Errorf("failed to extract directory entries from leaf block %d: %w", logBlock, err)
		}
	}

	return entries, nil
}

func (ext4 *FileSystem) listEntries(ino int64) ([]DirectoryEntry2, error) {
	inode, err := ext4.getInode(ino)
	if err != nil {
		return nil, xerrors.Errorf("failed to get inode(%d): %w", ino, err)
	}

	if inode.UsesInlineData() {
		return nil, readable(inode)
	}
	if inode.UsesDirectoryHashTree() {
		return ext4.listEntriesHTree(inode)
	}

	blockSize := ext4.sb.GetBlockSize()

	if !inode.UsesExtents() {
		var dirEntries []DirectoryEntry2

		blockAddresses, err := ext4.directoryBlockAddresses(inode)
		if err != nil {
			return nil, err
		}

		seen := dirBlocks{}
		for _, blockAddress := range blockAddresses {
			if blockAddress == 0 {
				continue
			}
			if err := ext4.checkBlock(int64(blockAddress)); err != nil {
				return nil, err
			}
			if err := seen.use(int64(blockAddress) * blockSize); err != nil {
				return nil, err
			}

			buf := make([]byte, blockSize)
			_, err = ext4.r.ReadAt(buf, int64(blockAddress)*blockSize)
			if err != nil {
				return nil, xerrors.Errorf("failed to read directory block at %#x: %w", blockAddress, err)
			}

			dirEntries, err = appendDirEntries(dirEntries, buf)
			if err != nil {
				return nil, xerrors.Errorf("failed to extract directory entries: %w", err)
			}
		}
		return dirEntries, nil
	}

	extents, err := ext4.directoryExtents(inode)
	if err != nil {
		return nil, err
	}

	var entries []DirectoryEntry2
	for _, e := range extents {
		if e.IsUninitialized() {
			return nil, xerrors.Errorf("failed to list directory entries: uninitialized extent at logical block %d", e.Block)
		}
		if e.offset() < 0 || e.offset() > ext4.maxBlocks() {
			return nil, xerrors.Errorf("directory extent at block %d is outside the volume", e.offset())
		}
		offset := e.offset() * blockSize
		size := blockSize * int64(e.GetLen())
		for size > 0 {
			chunk := size
			if chunk > maxDirReadChunk {
				chunk = maxDirReadChunk
			}
			buf := make([]byte, chunk)
			_, err := ext4.r.ReadAt(buf, offset)
			if err != nil {
				return nil, xerrors.Errorf("failed to read directory blocks at offset %#x: %w", offset, err)
			}
			// Block by block: no entry reaches into the next one, and a
			// damaged block does not hide those behind it.
			for ; len(buf) > 0; buf = buf[blockSize:] {
				entries, err = appendDirEntries(entries, buf[:blockSize])
				if err != nil {
					return nil, xerrors.Errorf("failed to extract directory entries: %w", err)
				}
			}
			offset += chunk
			size -= chunk
		}
	}
	return entries, nil
}

func (ext4 *FileSystem) Stat(name string) (fs.FileInfo, error) {
	const op = "stat"

	ino, inode, err := ext4.walk(name, 0)
	if err != nil {
		return nil, ext4.wrapError(op, name, err)
	}
	return FileInfo{name: baseName(name), ino: ino, inode: newListedInode(inode)}, nil
}

// baseName returns the last element of an fs path; "/" for the root.
func baseName(name string) string {
	cleaned := path.Clean("/" + name)
	if cleaned == "/" {
		return "/"
	}
	return path.Base(cleaned)
}

// ReadDirInfo describes name without following a symbolic link in the last
// component (the parents are resolved).
func (ext4 *FileSystem) ReadDirInfo(name string) (fs.FileInfo, error) {
	cleaned := path.Clean("/" + name)
	if cleaned == "/" {
		inode, err := ext4.getInode(rootInodeNumber)
		if err != nil {
			return nil, xerrors.Errorf("failed to parse root inode: %w", err)
		}
		return FileInfo{
			name:  "/",
			ino:   rootInodeNumber,
			inode: newListedInode(inode),
		}, nil
	}

	dirName, fileName := path.Split(cleaned)
	if fileName == "" {
		return nil, fs.ErrNotExist
	}
	dirIno, dirInode, err := ext4.walk(dirName, 0)
	if err != nil {
		return nil, xerrors.Errorf("failed to read dir entry: %w", err)
	}
	if !dirInode.IsDir() {
		return nil, xerrors.Errorf("%s is file, directory: %w", dirName, fs.ErrNotExist)
	}
	ino, err := ext4.lookup(dirIno, fileName)
	if err != nil {
		return nil, err
	}
	inode, err := ext4.getInode(ino)
	if err != nil {
		return nil, xerrors.Errorf("failed to get inode(%d): %w", ino, err)
	}
	return FileInfo{name: fileName, ino: ino, inode: newListedInode(inode)}, nil
}

func (ext4 *FileSystem) Open(name string) (fs.File, error) {
	const op = "open"

	trimmed := strings.TrimPrefix(name, "/")
	if !fs.ValidPath(trimmed) {
		return nil, ext4.wrapError(op, name, fs.ErrInvalid)
	}

	ino, inode, err := ext4.walk(trimmed, 0)
	if err != nil {
		return nil, ext4.wrapError(op, name, err)
	}
	if inode.IsDir() {
		return nil, ext4.wrapError(op, name, fs.ErrNotExist)
	}

	f, err := ext4.openInode(path.Base(trimmed), ino, inode, name)
	if err != nil {
		return nil, xerrors.Errorf("failed to get file(inode: %d): %w", ino, err)
	}
	return f, nil
}

// readable refuses files whose blocks do not hold their contents: read as block
// numbers or as they are, they gave wrong data without an error.
func readable(inode *Inode) error {
	switch {
	case inode.UsesInlineData():
		return xerrors.New("its data is kept inside the inode (inline_data), which is not supported")
	case inode.UsesEncryption():
		return xerrors.New("it is encrypted (fscrypt); its contents cannot be read here")
	}
	return nil
}

// openInode opens the data of a file or of a long symbolic link.
func (ext4 *FileSystem) openInode(name string, ino int64, inode *Inode, filePath string) (*File, error) {
	if err := readable(inode); err != nil {
		return nil, err
	}
	fi := FileInfo{name: name, ino: ino, inode: newListedInode(inode)}
	if inode.UsesExtents() {
		return ext4.file(fi, inode, filePath)
	}
	return ext4.fileFromBlock(fi, inode, filePath)
}

func (ext4 *FileSystem) ReadLink(name string) (string, error) {
	di, err := ext4.ReadDirInfo(name)
	if err != nil {
		return "", xerrors.Errorf("failed to read dir info: %w", err)
	}
	fi, ok := di.(FileInfo)
	if !ok {
		return "", xerrors.Errorf("unspecified error, entry is not file info %+v", fi)
	}
	if !fi.IsSymlink() {
		return "", xerrors.Errorf("file is not symlink: %w", fs.ErrInvalid)
	}
	inode, err := ext4.getInode(fi.ino)
	if err != nil {
		return "", xerrors.Errorf("failed to get inode(%d): %w", fi.ino, err)
	}
	return ext4.readLink(fi.name, fi.ino, inode, name)
}

// readLink returns the target of the symbolic link inode, found as name in the
// folder it is in and as filePath by the caller.
func (ext4 *FileSystem) readLink(name string, ino int64, inode *Inode, filePath string) (string, error) {
	if err := readable(inode); err != nil {
		return "", err
	}
	size := inode.GetSize()
	if size < 0 {
		return "", xerrors.Errorf("symlink inode has an invalid size %d", size)
	}

	// Depending on the target size, it is stored either in the inode block or the extents
	if !inode.UsesExtents() && size <= int64(len(inode.BlockOrExtents)) {
		target := string(inode.BlockOrExtents[:size])
		if target == "" {
			return "", xerrors.New("symlink target is empty")
		}
		return path.Clean(target), nil
	}

	// A long target occupies at most one block, also for block-addressed
	// (ext2/ext3) file systems.
	if size > ext4.sb.GetBlockSize() {
		return "", xerrors.Errorf("symlink target of %d bytes exceeds the block size %d",
			size, ext4.sb.GetBlockSize())
	}
	f, err := ext4.openInode(name, ino, inode, filePath)
	if err != nil {
		return "", xerrors.Errorf("failed to create file reader: %w", err)
	}
	defer f.Close()

	target, err := io.ReadAll(f)
	if err != nil {
		return "", xerrors.Errorf("failed to read symlink target: %w", err)
	}
	if len(target) == 0 {
		return "", xerrors.New("symlink target is empty")
	}

	return path.Clean(string(target)), nil
}

func (ext4 *FileSystem) Lstat(name string) (fs.FileInfo, error) {
	const op = "lstat"

	info, err := ext4.ReadDirInfo(name)
	if err != nil {
		return nil, ext4.wrapError(op, name, err)
	}
	return info, nil
}

func (ext4 *FileSystem) fileFromBlock(fi FileInfo, inode *Inode, filePath string) (*File, error) {
	size := inode.GetSize()
	if size < 0 {
		return nil, xerrors.Errorf("inode size %d is invalid", size)
	}
	blockSize := ext4.sb.GetBlockSize()
	return &File{
		FileInfo:  fi,
		fs:        ext4,
		filePath:  filePath,
		size:      size,
		blockSize: blockSize,
		blocks: &blockAddressSource{
			fs:        ext4,
			addr:      parseBlockAddressing(inode),
			blockSize: blockSize,
		},
	}, nil
}

func (ext4 *FileSystem) file(fi FileInfo, inode *Inode, filePath string) (*File, error) {
	size := inode.GetSize()
	if size < 0 {
		return nil, xerrors.Errorf("inode size %d is invalid", size)
	}

	extents, err := ext4.Extents(inode)
	if err != nil {
		return nil, err
	}

	blockSize := ext4.sb.GetBlockSize()
	// Extents returns a slice we own, so it is filtered in place.
	tbl := extents[:0]
	for _, e := range extents {
		// Uninitialized (unwritten) extents should read as zeros;
		// omitting them from the table delegates to the sparse path in Read().
		if e.IsUninitialized() || e.GetLen() == 0 {
			continue
		}
		if err := ext4.checkBlock(e.offset()); err != nil {
			return nil, err
		}
		if e.offset()+int64(e.GetLen()) > ext4.maxBlocks()+1 {
			return nil, xerrors.Errorf("extent at block %d of %d blocks reaches beyond the volume",
				e.offset(), e.GetLen())
		}
		tbl = append(tbl, e)
	}

	// File and its extent table share one allocation.
	h := &struct {
		File
		table extentTable
	}{
		File: File{
			FileInfo:  fi,
			fs:        ext4,
			filePath:  filePath,
			size:      size,
			blockSize: blockSize,
		},
		table: extentTable{blockSize: blockSize, extents: tbl},
	}
	h.File.blocks = &h.table
	return &h.File, nil
}

func (ext4 *FileSystem) wrapError(op, path string, err error) error {
	return &fs.PathError{
		Op:   op,
		Path: path,
		Err:  err,
	}
}

func (ext4 *FileSystem) GetSuperBlock() Superblock {
	return ext4.sb
}
