package ext4_test

import (
	"bytes"
	"io"
	"io/fs"
	"testing"

	"github.com/masahiro331/go-ext4-filesystem/ext4"
)

// FuzzNewFS drives the whole parse stack with arbitrary volume content: a
// backup image may be corrupt or crafted, and no input may panic or make the
// reader allocate without bound.
func FuzzNewFS(f *testing.F) {
	f.Add([]byte{})
	f.Add(make([]byte, 2048))
	f.Add(standardImage(f))

	f.Fuzz(func(t *testing.T, data []byte) {
		r := io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data)))
		fsys, err := ext4.NewFS(*r, nil)
		if err != nil {
			return
		}

		entries, err := fsys.ReadDir(".")
		if err != nil {
			return
		}
		if len(entries) > 10_000 {
			t.Fatalf("ReadDir returned %d entries from a %d byte volume", len(entries), len(data))
		}
		if _, err := fsys.Stat("."); err != nil {
			t.Fatalf("Stat(.) on an opened file system: %v", err)
		}
		if len(entries) == 0 {
			return
		}
		first := entries[0]
		if _, err := first.Info(); err != nil {
			return
		}
		if first.IsDir() {
			return
		}
		fh, err := fsys.Open(first.Name())
		if err != nil {
			return
		}
		_, _ = io.CopyN(io.Discard, fh, 1<<20)
		_ = fh.Close()
	})
}

// FuzzWalkTree walks the whole tree of arbitrary volume content, resolving
// every entry by path (Stat, Open, ReadLink). A crafted image must never
// panic, loop on symbolic links, or return an unbounded tree.
func FuzzWalkTree(f *testing.F) {
	f.Add(standardImage(f))
	f.Add(largeDirImage(f, 20))

	f.Fuzz(func(t *testing.T, data []byte) {
		r := io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data)))
		fsys, err := ext4.NewFS(*r, nil)
		if err != nil {
			return
		}
		visited := 0
		_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if visited++; visited > 2000 {
				return fs.SkipAll
			}
			_, _ = fsys.Stat(p)
			_, _ = fsys.Lstat(p)
			if d.Type()&fs.ModeSymlink != 0 {
				_, _ = fsys.ReadLink(p)
				return nil
			}
			if !d.IsDir() {
				if fh, err := fsys.Open(p); err == nil {
					_, _ = io.CopyN(io.Discard, fh, 1<<16)
					_ = fh.Close()
				}
			}
			return nil
		})
	})
}
