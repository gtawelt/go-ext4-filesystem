package ext4

import "encoding/binary"

// GroupDescriptor32 is 32 byte
type GroupDescriptor32 struct {
	BlockBitmapLo     uint32 `struc:"uint32,little"`
	InodeBitmapLo     uint32 `struc:"uint32,little"`
	InodeTableLo      uint32 `struc:"uint32,little"`
	FreeBlocksCountLo uint16 `struc:"uint16,little"`
	FreeInodesCountLo uint16 `struc:"uint16,little"`
	UsedDirsCountLo   uint16 `struc:"uint16,little"`
	Flags             uint16 `struc:"uint16,little"`
	ExcludeBitmapLo   uint32 `struc:"uint32,little"`
	BlockBitmapCsumLo uint16 `struc:"uint16,little"`
	InodeBitmapCsumLo uint16 `struc:"uint16,little"`
	ItableUnusedLo    uint16 `struc:"uint16,little"`
	Checksum          uint16 `struc:"uint16,little"`
}

// GroupDescriptor is 64 byte
type GroupDescriptor struct {
	GroupDescriptor32
	BlockBitmapHi     uint32 `struc:"uint32,little"`
	InodeBitmapHi     uint32 `struc:"uint32,little"`
	InodeTableHi      uint32 `struc:"uint32,little"`
	FreeBlocksCountHi uint16 `struc:"uint16,little"`
	FreeInodesCountHi uint16 `struc:"uint16,little"`
	UsedDirsCountHi   uint16 `struc:"uint16,little"`
	ItableUnusedHi    uint16 `struc:"uint16,little"`
	ExcludeBitmapHi   uint32 `struc:"uint32,little"`
	BlockBitmapCsumHi uint16 `struc:"uint16,little"`
	InodeBitmapCsumHi uint16 `struc:"uint16,little"`
	Reserved          uint32 `struc:"uint32,little"`
}

// parseGroupDescriptor decodes one 32 or 64 byte descriptor.
func parseGroupDescriptor(b []byte, wide bool) GroupDescriptor {
	var gd GroupDescriptor
	le := binary.LittleEndian
	if len(b) < 32 {
		return gd
	}
	gd.BlockBitmapLo = le.Uint32(b[0x00:])
	gd.InodeBitmapLo = le.Uint32(b[0x04:])
	gd.InodeTableLo = le.Uint32(b[0x08:])
	gd.FreeBlocksCountLo = le.Uint16(b[0x0c:])
	gd.FreeInodesCountLo = le.Uint16(b[0x0e:])
	gd.UsedDirsCountLo = le.Uint16(b[0x10:])
	gd.Flags = le.Uint16(b[0x12:])
	gd.ExcludeBitmapLo = le.Uint32(b[0x14:])
	gd.BlockBitmapCsumLo = le.Uint16(b[0x18:])
	gd.InodeBitmapCsumLo = le.Uint16(b[0x1a:])
	gd.ItableUnusedLo = le.Uint16(b[0x1c:])
	gd.Checksum = le.Uint16(b[0x1e:])

	if !wide || len(b) < 64 {
		return gd
	}
	gd.BlockBitmapHi = le.Uint32(b[0x20:])
	gd.InodeBitmapHi = le.Uint32(b[0x24:])
	gd.InodeTableHi = le.Uint32(b[0x28:])
	gd.FreeBlocksCountHi = le.Uint16(b[0x2c:])
	gd.FreeInodesCountHi = le.Uint16(b[0x2e:])
	gd.UsedDirsCountHi = le.Uint16(b[0x30:])
	gd.ItableUnusedHi = le.Uint16(b[0x32:])
	gd.ExcludeBitmapHi = le.Uint32(b[0x34:])
	gd.BlockBitmapCsumHi = le.Uint16(b[0x38:])
	gd.InodeBitmapCsumHi = le.Uint16(b[0x3a:])
	gd.Reserved = le.Uint32(b[0x3c:])
	return gd
}

// GetInodeBitmapLoc is ...
func (gd *GroupDescriptor) GetInodeBitmapLoc(featureInCompat64bit bool) int64 {
	if featureInCompat64bit {
		return (int64(gd.InodeBitmapHi) << 32) | int64(gd.InodeBitmapLo)
	}
	return int64(gd.InodeBitmapLo)
}

// GetInodeTableLoc is ...
func (gd *GroupDescriptor) GetInodeTableLoc(featureInCompat64bit bool) int64 {
	if featureInCompat64bit {
		return (int64(gd.InodeTableHi) << 32) | int64(gd.InodeTableLo)
	}
	return int64(gd.InodeTableLo)
}

// GetBlockBitmapLoc is ...
func (gd *GroupDescriptor) GetBlockBitmapLoc(featureInCompat64bit bool) int64 {
	if featureInCompat64bit {
		return (int64(gd.BlockBitmapHi) << 32) | int64(gd.BlockBitmapLo)
	}
	return int64(gd.BlockBitmapLo)
}
