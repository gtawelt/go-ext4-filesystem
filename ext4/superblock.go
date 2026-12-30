package ext4

import "golang.org/x/xerrors"

// Superblock is ref https://ext4.wiki.kernel.org/index.php/Ext4_Disk_Layout

type Superblock struct {
	InodeCount           uint32     `struc:"uint32,little"`
	BlockCountLo         uint32     `struc:"uint32,little"`
	RBlockCountLo        uint32     `struc:"uint32,little"`
	FreeBlockCountLo     uint32     `struc:"uint32,little"`
	FreeInodeCount       uint32     `struc:"uint32,little"`
	FirstDataBlock       uint32     `struc:"uint32,little"`
	LogBlockSize         uint32     `struc:"uint32,little"`
	LogClusterSize       uint32     `struc:"uint32,little"`
	BlockPerGroup        uint32     `struc:"uint32,little"`
	ClusterPerGroup      uint32     `struc:"uint32,little"`
	InodePerGroup        uint32     `struc:"uint32,little"`
	Mtime                uint32     `struc:"uint32,little"`
	Wtime                uint32     `struc:"uint32,little"`
	MntCount             uint16     `struc:"uint16,little"`
	MaxMntCount          uint16     `struc:"uint16,little"`
	Magic                uint16     `struc:"uint16,little"`
	State                uint16     `struc:"uint16,little"`
	Errors               uint16     `struc:"uint16,little"`
	MinorRevLevel        uint16     `struc:"uint16,little"`
	Lastcheck            uint32     `struc:"uint32,little"`
	Checkinterval        uint32     `struc:"uint32,little"`
	CreatorOs            uint32     `struc:"uint32,little"`
	RevLevel             uint32     `struc:"uint32,little"`
	DefResuid            uint16     `struc:"uint16,little"`
	DefResgid            uint16     `struc:"uint16,little"`
	FirstIno             uint32     `struc:"uint32,little"`
	InodeSize            uint16     `struc:"uint16,little"`
	BlockGroupNr         uint16     `struc:"uint16,little"`
	FeatureCompat        uint32     `struc:"uint32,little"`
	FeatureIncompat      uint32     `struc:"uint32,little"`
	FeatureRoCompat      uint32     `struc:"uint32,little"`
	UUID                 [16]byte   `struc:"[16]byte"`
	VolumeName           [16]byte   `struc:"[16]byte"`
	LastMounted          [64]byte   `struc:"[64]byte"`
	AlgorithmUsageBitmap uint32     `struc:"uint32,little"`
	PreallocBlocks       byte       `struc:"byte"`
	PreallocDirBlocks    byte       `struc:"byte"`
	ReservedGdtBlocks    uint16     `struc:"uint16,little"`
	JournalUUID          [16]byte   `struc:"[16]byte"`
	JournalInum          uint32     `struc:"uint32,little"`
	JournalDev           uint32     `struc:"uint32,little"`
	LastOrphan           uint32     `struc:"uint32,little"`
	HashSeed             [4]uint32  `struc:"[4]uint32,little"`
	DefHashVersion       byte       `struc:"byte"`
	JnlBackupType        byte       `struc:"byte"`
	DescSize             uint16     `struc:"uint16,little"`
	DefaultMountOpts     uint32     `struc:"uint32,little"`
	FirstMetaBg          uint32     `struc:"uint32,little"`
	MkfTime              uint32     `struc:"uint32,little"`
	JnlBlocks            [17]uint32 `struc:"[17]uint32,little"`
	BlockCountHi         uint32     `struc:"uint32,little"`
	RBlockCountHi        uint32     `struc:"uint32,little"`
	FreeBlockCountHi     uint32     `struc:"uint32,little"`
	MinExtraIsize        uint16     `struc:"uint16,little"`
	WantExtraIsize       uint16     `struc:"uint16,little"`
	Flags                uint32     `struc:"uint32,little"`
	RaidStride           uint16     `struc:"uint16,little"`
	MmpUpdateInterval    uint16     `struc:"uint16,little"`
	MmpBlock             uint64     `struc:"uint64,little"`
	RaidStripeWidth      uint32     `struc:"uint32,little"`
	LogGroupPerFlex      byte       `struc:"byte"`
	ChecksumType         byte       `struc:"byte"`
	EncryptionLevel      byte       `struc:"byte"`
	ReservedPad          byte       `struc:"byte"`
	KbyteWritten         uint64     `struc:"uint64,little"`
	SnapshotInum         uint32     `struc:"uint32,little"`
	SnapshotID           uint32     `struc:"uint32,little"`
	SnapshotRBlockCount  uint64     `struc:"uint64,little"`
	SnapshotList         uint32     `struc:"uint32,little"`
	ErrorCount           uint32     `struc:"uint32,little"`
	FirstErrorTime       uint32     `struc:"uint32,little"`
	FirstErrorIno        uint32     `struc:"uint32,little"`
	FirstErrorBlock      uint64     `struc:"uint64,little"`
	FirstErrorFunc       [32]byte   `struc:"[32]pad"`
	FirstErrorLine       uint32     `struc:"uint32,little"`
	LastErrorTime        uint32     `struc:"uint32,little"`
	LastErrorIno         uint32     `struc:"uint32,little"`
	LastErrorLine        uint32     `struc:"uint32,little"`
	LastErrorBlock       uint64     `struc:"uint64,little"`
	LastErrorFunc        [32]byte   `struc:"[32]pad"`
	MountOpts            [64]byte   `struc:"[64]pad"`
	UsrQuotaInum         uint32     `struc:"uint32,little"`
	GrpQuotaInum         uint32     `struc:"uint32,little"`
	OverheadClusters     uint32     `struc:"uint32,little"`
	BackupBgs            [2]uint32  `struc:"[2]uint32,little"`
	EncryptAlgos         [4]byte    `struc:"[4]pad"`
	EncryptPwSalt        [16]byte   `struc:"[16]pad"`
	LpfIno               uint32     `struc:"uint32,little"`
	PrjQuotaInum         uint32     `struc:"uint32,little"`
	ChecksumSeed         uint32     `struc:"uint32,little"`
	Reserved             [98]uint32 `struc:"[98]uint32,little"`
	Checksum             uint32     `struc:"uint32,little"`
}

func (sb *Superblock) FeatureCompatDirPrealloc() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_DIR_PREALLOC != 0)
}
func (sb *Superblock) FeatureCompatImagicInodes() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_IMAGIC_INODES != 0)
}
func (sb *Superblock) FeatureCompatHas_journal() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_HAS_JOURNAL != 0)
}
func (sb *Superblock) FeatureCompatExtAttr() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_EXT_ATTR != 0)
}
func (sb *Superblock) FeatureCompatResizeInode() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_RESIZE_INODE != 0)
}
func (sb *Superblock) FeatureCompatDirIndex() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_DIR_INDEX != 0)
}
func (sb *Superblock) FeatureCompatSparseSuper2() bool {
	return (sb.FeatureCompat&FEATURE_COMPAT_SPARSE_SUPER2 != 0)
}
func (sb *Superblock) FeatureRoCompatSparseSuper() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_SPARSE_SUPER != 0)
}
func (sb *Superblock) FeatureRoCompatLargeFile() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_LARGE_FILE != 0)
}
func (sb *Superblock) FeatureRoCompatBtreeDir() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_BTREE_DIR != 0)
}
func (sb *Superblock) FeatureRoCompatHugeFile() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_HUGE_FILE != 0)
}
func (sb *Superblock) FeatureRoCompatGdtCsum() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_GDT_CSUM != 0)
}
func (sb *Superblock) FeatureRoCompatDirNlink() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_DIR_NLINK != 0)
}
func (sb *Superblock) FeatureRoCompatExtraIsize() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_EXTRA_ISIZE != 0)
}
func (sb *Superblock) FeatureRoCompatQuota() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_QUOTA != 0)
}
func (sb *Superblock) FeatureRoCompatBigalloc() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_BIGALLOC != 0)
}
func (sb *Superblock) FeatureRoCompatMetadataCsum() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_METADATA_CSUM != 0)
}
func (sb *Superblock) FeatureRoCompatReadonly() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_READONLY != 0)
}
func (sb *Superblock) FeatureRoCompatProject() bool {
	return (sb.FeatureRoCompat&FEATURE_RO_COMPAT_PROJECT != 0)
}

func (sb *Superblock) FeatureIncompatCompression() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_COMPRESSION != 0)
}
func (sb *Superblock) FeatureIncompatFiletype() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_FILETYPE != 0)
}
func (sb *Superblock) FeatureIncompatRecover() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_RECOVER != 0)
}
func (sb *Superblock) FeatureIncompatJournalDev() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_JOURNAL_DEV != 0)
}
func (sb *Superblock) FeatureIncompatMetaBg() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_META_BG != 0)
}
func (sb *Superblock) FeatureIncompatExtents() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_EXTENTS != 0)
}
func (sb *Superblock) FeatureIncompatMmp() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_MMP != 0)
}
func (sb *Superblock) FeatureIncompatFlexBg() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_FLEX_BG != 0)
}
func (sb *Superblock) FeatureIncompatEaInode() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_EA_INODE != 0)
}
func (sb *Superblock) FeatureIncompatDirdata() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_DIRDATA != 0)
}
func (sb *Superblock) FeatureIncompatCsumSeed() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_CSUM_SEED != 0)
}
func (sb *Superblock) FeatureIncompatLargedir() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_LARGEDIR != 0)
}
func (sb *Superblock) FeatureIncompatInlineData() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_INLINE_DATA != 0)
}
func (sb *Superblock) FeatureIncompatEncrypt() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_ENCRYPT != 0)
}

func (sb *Superblock) FeatureInCompat64bit() bool {
	return (sb.FeatureIncompat&FEATURE_INCOMPAT_64BIT != 0)
}

func (sb *Superblock) GetBlockCount() int64 {
	if sb.FeatureInCompat64bit() {
		return (int64(sb.BlockCountHi) << 32) | int64(sb.BlockCountLo)
	}
	return int64(sb.BlockCountLo)
}

func (sb *Superblock) GetGroupDescriptorTableCount() uint32 {
	if sb.BlockPerGroup == 0 {
		return 0
	}
	blockCount := sb.GetBlockCount() - int64(sb.FirstDataBlock)
	if blockCount <= 0 {
		return 0
	}
	groups := (blockCount + int64(sb.BlockPerGroup) - 1) / int64(sb.BlockPerGroup)
	if groups > 1<<32-1 {
		// Not a real file system; validate() rejects the count against the
		// volume. Clamp instead of wrapping into a small, valid-looking value.
		return 1<<32 - 1
	}
	return uint32(groups) // #nosec G115 -- clamped above
}

func (sb *Superblock) GetGroupDescriptorCount() uint32 {
	ngroups := int64(sb.GetGroupDescriptorTableCount())
	blockSize := sb.GetBlockSize()
	count := (ngroups*sb.DescSizeBytes() + blockSize - 1) / blockSize
	if count > 1<<32-1 {
		return 1<<32 - 1
	}
	return uint32(count) // #nosec G115 -- clamped above
}

func (sb *Superblock) GetBlockSize() int64 {
	return int64(1024 << uint(sb.LogBlockSize))
}

func (sb *Superblock) GetGroupsPerFlex() int64 {
	return 1 << sb.LogGroupPerFlex
}

// DescSizeBytes is the on-disk size of one group descriptor.
func (sb *Superblock) DescSizeBytes() int64 {
	if sb.FeatureInCompat64bit() {
		return 64
	}
	return 32
}

// EffectiveInodeSize is the on-disk inode size. Revision 0 file systems
// (ext2) have no i_inode_size field; there the inodes are 128 bytes.
func (sb *Superblock) EffectiveInodeSize() int64 {
	if sb.InodeSize == 0 && sb.RevLevel == 0 {
		return minInodeSize
	}
	return int64(sb.InodeSize)
}

// validate rejects superblocks that would make the reader divide by zero,
// allocate without bound or misread the layout. A guest file system comes
// from a backup image that may be corrupt or crafted.
func (sb *Superblock) validate(volumeSize int64) error {
	if sb.Magic != 0xEF53 {
		return xerrors.Errorf("unexpected ext4 magic %#x", sb.Magic)
	}
	if sb.LogBlockSize > maxBlockSizeLog {
		return xerrors.Errorf("ext4 block size 1024<<%d exceeds 64 KiB", sb.LogBlockSize)
	}
	blockSize := sb.GetBlockSize()

	if sb.BlockPerGroup == 0 || sb.InodePerGroup == 0 {
		return xerrors.Errorf("invalid super block: blocks per group %d, inodes per group %d",
			sb.BlockPerGroup, sb.InodePerGroup)
	}
	// Both bitmaps describe one block, so a group cannot be larger.
	if int64(sb.BlockPerGroup) > blockSize*8 {
		return xerrors.Errorf("ext4 superblock: %d blocks per group do not fit a %d byte bitmap",
			sb.BlockPerGroup, blockSize)
	}
	if int64(sb.InodePerGroup) > blockSize*8 {
		return xerrors.Errorf("ext4 superblock: %d inodes per group do not fit a %d byte bitmap",
			sb.InodePerGroup, blockSize)
	}
	if sb.RevLevel > 0 && (sb.InodeSize < minInodeSize || int64(sb.InodeSize) > blockSize) {
		return xerrors.Errorf("ext4 superblock: implausible inode size %d for %d byte blocks",
			sb.InodeSize, blockSize)
	}
	if sb.InodeCount == 0 {
		return xerrors.New("ext4 superblock names no inodes")
	}
	blockCount := sb.GetBlockCount()
	if blockCount <= 0 {
		return xerrors.Errorf("ext4 superblock names %d blocks", blockCount)
	}
	if int64(sb.FirstDataBlock) >= blockCount {
		return xerrors.Errorf("ext4 superblock: first data block %d beyond the last block %d",
			sb.FirstDataBlock, blockCount)
	}
	groups := int64(sb.GetGroupDescriptorTableCount())
	if groups <= 0 {
		return xerrors.New("ext4 superblock names no block groups")
	}

	// Only a file system of one group (a small image not made by mke2fs) may
	// have fewer blocks in a group.
	if sb.BlockPerGroup < minBlocksPerGroup && groups > 1 {
		return xerrors.Errorf("implausible ext4 superblock: %d blocks per group", sb.BlockPerGroup)
	}

	// The layouts below are read with fixed assumptions; refuse file systems
	// that store their data differently instead of returning wrong content.
	// Inline data and encryption are properties of a file (see readable).
	if sb.FeatureRoCompatBigalloc() {
		return xerrors.New("bigalloc file systems are not supported")
	}
	if sb.FeatureIncompatCompression() {
		return xerrors.New("compressed file systems are not supported")
	}
	if sb.FeatureIncompatJournalDev() {
		return xerrors.New("an external journal device is not a file system")
	}

	if volumeSize > 0 {
		// Every block the superblock names has to fit in the volume (the
		// last one may be cut off), and the group descriptor table with it.
		if blockCount*blockSize > volumeSize+blockSize {
			return xerrors.Errorf("ext4 superblock names %d blocks of %d bytes, the volume holds %d bytes",
				blockCount, blockSize, volumeSize)
		}
		gdtOffset := (int64(sb.FirstDataBlock) + 1) * blockSize
		if gdtOffset >= volumeSize {
			return xerrors.Errorf("ext4 group descriptor table at offset %#x is outside the volume (%d bytes)",
				gdtOffset, volumeSize)
		}
		// With meta_bg the descriptors are spread over the volume.
		if !sb.FeatureIncompatMetaBg() && groups*sb.DescSizeBytes() > volumeSize-gdtOffset {
			return xerrors.Errorf("ext4 group descriptor table of %d groups is outside the volume",
				groups)
		}
	}
	return nil
}
