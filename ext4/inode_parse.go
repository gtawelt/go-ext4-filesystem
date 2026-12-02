package ext4

import (
	"encoding/binary"

	"golang.org/x/xerrors"
)

// parseInode decodes an inode from at least inodeCoreSize bytes. Fields
// beyond the given length stay zero, which is what an ext2/ext3 inode (128
// bytes) expects for the extended fields.
func parseInode(b []byte) (Inode, error) {
	var in Inode
	if len(b) < inodeCoreSize {
		return in, xerrors.Errorf("inode shorter than %d bytes: %d", inodeCoreSize, len(b))
	}
	le := binary.LittleEndian
	in.Mode = le.Uint16(b[0x00:])
	in.UID = le.Uint16(b[0x02:])
	in.SizeLo = le.Uint32(b[0x04:])
	in.Atime = le.Uint32(b[0x08:])
	in.Ctime = le.Uint32(b[0x0c:])
	in.Mtime = le.Uint32(b[0x10:])
	in.Dtime = le.Uint32(b[0x14:])
	in.GID = le.Uint16(b[0x18:])
	in.LinksCount = le.Uint16(b[0x1a:])
	in.BlocksLo = le.Uint32(b[0x1c:])
	in.Flags = le.Uint32(b[0x20:])
	in.Osd1 = le.Uint32(b[0x24:])
	copy(in.BlockOrExtents[:], b[0x28:0x64])
	in.Generation = le.Uint32(b[0x64:])
	in.FileACLLo = le.Uint32(b[0x68:])
	in.SizeHigh = le.Uint32(b[0x6c:])
	in.ObsoFaddr = le.Uint32(b[0x70:])
	in.BlocksHigh = le.Uint16(b[0x74:])
	in.FileACLHigh = le.Uint16(b[0x76:])
	in.UIDHigh = le.Uint16(b[0x78:])
	in.GIDHigh = le.Uint16(b[0x7a:])
	in.ChecksumLow = le.Uint16(b[0x7c:])
	in.Unused = le.Uint16(b[0x7e:])

	// The extended fields exist only if the on-disk inode is large enough.
	if len(b) >= 0x84 {
		in.ExtraIsize = le.Uint16(b[0x80:])
		in.ChecksumHi = le.Uint16(b[0x82:])
	}
	if len(b) >= 0xa0 {
		in.CtimeExtra = le.Uint32(b[0x84:])
		in.MtimeExtra = le.Uint32(b[0x88:])
		in.AtimeExtra = le.Uint32(b[0x8c:])
		in.Crtime = le.Uint32(b[0x90:])
		in.CrtimeExtra = le.Uint32(b[0x94:])
		in.VersionHi = le.Uint32(b[0x98:])
		in.Projid = le.Uint32(b[0x9c:])
	}
	return in, nil
}

// parseExtentHeader decodes the 12 byte header at the start of an extent node.
func parseExtentHeader(b []byte) (ExtentHeader, error) {
	var h ExtentHeader
	if len(b) < extentHeaderSize {
		return h, xerrors.New("extent node too small")
	}
	le := binary.LittleEndian
	h.Magic = le.Uint16(b[0x00:])
	h.Entries = le.Uint16(b[0x02:])
	h.Max = le.Uint16(b[0x04:])
	h.Depth = le.Uint16(b[0x06:])
	h.Generation = le.Uint32(b[0x08:])
	return h, nil
}

func parseExtent(b []byte) Extent {
	le := binary.LittleEndian
	return Extent{
		Block:   le.Uint32(b[0x00:]),
		Len:     le.Uint16(b[0x04:]),
		StartHi: le.Uint16(b[0x06:]),
		StartLo: le.Uint32(b[0x08:]),
	}
}

func parseExtentInternal(b []byte) ExtentInternal {
	le := binary.LittleEndian
	return ExtentInternal{
		Block:    le.Uint32(b[0x00:]),
		LeafLow:  le.Uint32(b[0x04:]),
		LeafHigh: le.Uint16(b[0x08:]),
		Unused:   le.Uint16(b[0x0a:]),
	}
}

// parseBlockAddressing decodes the 15 block pointers stored in i_block.
func parseBlockAddressing(in *Inode) BlockAddressing {
	var a BlockAddressing
	le := binary.LittleEndian
	for i := 0; i < 12; i++ {
		a.DirectBlock[i] = le.Uint32(in.BlockOrExtents[i*4:])
	}
	a.SingleIndirectBlock = le.Uint32(in.BlockOrExtents[48:])
	a.DoubleIndirectBlock = le.Uint32(in.BlockOrExtents[52:])
	a.TripleIndirectBlock = le.Uint32(in.BlockOrExtents[56:])
	return a
}
