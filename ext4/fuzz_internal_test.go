package ext4

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func FuzzAppendDirEntries(f *testing.F) {
	seed := make([]byte, 64)
	binary.LittleEndian.PutUint32(seed[0:], 5)
	binary.LittleEndian.PutUint16(seed[4:], 20)
	seed[6] = 4
	copy(seed[8:], "file")
	f.Add([]byte{})
	f.Add(seed)
	f.Add(bytes.Repeat([]byte{0xFF}, 4096))

	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := appendDirEntries(nil, data)
		if err != nil {
			return
		}
		if len(entries) > maxDirEntries {
			t.Fatalf("parsed %d entries, more than maxDirEntries", len(entries))
		}
		for _, e := range entries {
			if len(e.Name) > int(e.RecLen) {
				t.Fatalf("entry name %q longer than its record %d", e.Name, e.RecLen)
			}
		}
	})
}

func FuzzParseInode(f *testing.F) {
	f.Add(make([]byte, inodeCoreSize))
	f.Add(make([]byte, inodeMaxSize))
	f.Add(bytes.Repeat([]byte{0xA5}, inodeMaxSize))

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = parseInode(data)
	})
}

func FuzzExtentWalk(f *testing.F) {
	f.Add(make([]byte, 60))
	f.Add([]byte{0x0A, 0xF3, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		// A small zero volume: every child block number is out of range, so
		// the walk has to stop with an error instead of recursing or reading
		// outside the volume.
		fsys := testVolume(4096*4, 2)
		var inode Inode
		copy(inode.BlockOrExtents[:], data)
		_, _ = fsys.Extents(&inode)
	})
}
