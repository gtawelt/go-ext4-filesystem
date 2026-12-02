package ext4_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"testing"

	"github.com/masahiro331/go-ext4-filesystem/ext4"
)

func benchFS(b *testing.B, image []byte) *ext4.FileSystem {
	b.Helper()
	r := io.NewSectionReader(bytes.NewReader(image), 0, int64(len(image)))
	fsys, err := ext4.NewFS(*r, nil)
	if err != nil {
		b.Fatalf("NewFS: %v", err)
	}
	return fsys
}

// BenchmarkFileRead measures the read path of a 4 MiB file in one extent.
func BenchmarkFileRead(b *testing.B) {
	image, size := bigFileImage(b, 1024)
	fsys := benchFS(b, image)

	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f, err := fsys.Open("big.bin")
		if err != nil {
			b.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, f); err != nil {
			b.Fatal(err)
		}
		f.Close()
	}
}

// BenchmarkOpenInLargeDirectory opens all 300 files of one directory. The
// directory is listed once per open unless the reader caches it.
func BenchmarkOpenInLargeDirectory(b *testing.B) {
	const files = 300
	fsys := benchFS(b, largeDirImage(b, files))

	names := make([]string, files)
	for i := range names {
		names[i] = fmt.Sprintf("file%05d", i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, name := range names {
			f, err := fsys.Open(name)
			if err != nil {
				b.Fatal(err)
			}
			f.Close()
		}
	}
}

// BenchmarkReadDirLargeDirectory lists a directory with 2000 entries.
func BenchmarkReadDirLargeDirectory(b *testing.B) {
	fsys := benchFS(b, largeDirImage(b, 2000))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entries, err := fsys.ReadDir(".")
		if err != nil {
			b.Fatal(err)
		}
		if len(entries) != 2000 {
			b.Fatalf("listed %d entries", len(entries))
		}
	}
}

// BenchmarkWalkTree walks a directory tree and reads every file.
func BenchmarkWalkTree(b *testing.B) {
	fsys := benchFS(b, largeDirImage(b, 300))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n := 0
		err := fs.WalkDir(fsys, "/", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			f, err := fsys.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(io.Discard, f)
			n++
			return err
		})
		if err != nil {
			b.Fatal(err)
		}
		if n != 300 {
			b.Fatalf("walked %d files", n)
		}
	}
}
