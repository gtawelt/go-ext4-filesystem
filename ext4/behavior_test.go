package ext4_test

import (
	"bytes"
	"io"
	"io/fs"
	"sort"
	"sync"
	"testing"

	"github.com/masahiro331/go-ext4-filesystem/ext4"
)

func openFS(t testing.TB, image []byte) *ext4.FileSystem {
	t.Helper()
	r := io.NewSectionReader(bytes.NewReader(image), 0, int64(len(image)))
	fsys, err := ext4.NewFS(*r, nil)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}
	return fsys
}

func readFile(t testing.TB, fsys fs.FS, name string) string {
	t.Helper()
	f, err := fsys.Open(name)
	if err != nil {
		t.Fatalf("Open(%q): %v", name, err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("ReadAll(%q): %v", name, err)
	}
	return string(data)
}

func names(entries []fs.DirEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNewFSStandardImage(t *testing.T) {
	image := standardImage(t)
	fsys := openFS(t, image)

	sb := fsys.GetSuperBlock()
	if sb.Magic != 0xEF53 || sb.GetBlockSize() != testBlockSize || sb.GetBlockCount() != int64(len(image)/testBlockSize) {
		t.Fatalf("unexpected super block: %+v", sb)
	}

	root, err := fsys.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	want := []string{"file.txt", "lib", "link.txt", "sub", "usr"}
	if got := names(root); !equalStrings(got, want) {
		t.Errorf("root entries = %v, want %v", got, want)
	}

	info, err := fsys.Stat("/")
	if err != nil {
		t.Fatalf("Stat(/): %v", err)
	}
	if info.Name() != "/" || !info.IsDir() {
		t.Errorf("Stat(/) = %q dir=%v, want \"/\" dir", info.Name(), info.IsDir())
	}

	if _, err := fsys.ReadDir("file.txt"); err == nil {
		t.Error("ReadDir on a regular file should fail")
	}
	if _, err := fsys.Stat("missing"); err == nil {
		t.Error("Stat on a missing name should fail")
	}
}

func TestOpenReadFile(t *testing.T) {
	fsys := openFS(t, standardImage(t))

	if got, want := readFile(t, fsys, "file.txt"), "hello ext4"; got != want {
		t.Errorf("file.txt = %q, want %q", got, want)
	}
	if got, want := readFile(t, fsys, "/sub/deep.txt"), "deep content"; got != want {
		t.Errorf("sub/deep.txt = %q, want %q", got, want)
	}

	info, err := fsys.Stat("file.txt")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size() != int64(len("hello ext4")) {
		t.Errorf("size = %d, want %d", info.Size(), len("hello ext4"))
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("perm = %o, want 644", info.Mode().Perm())
	}
	if info.Name() != "file.txt" {
		t.Errorf("name = %q, want file.txt", info.Name())
	}
}

func TestOpenFollowsSymlinks(t *testing.T) {
	fsys := openFS(t, standardImage(t))

	// The last component is a symbolic link.
	if got, want := readFile(t, fsys, "link.txt"), "hello ext4"; got != want {
		t.Errorf("link.txt = %q, want %q", got, want)
	}
	// A symbolic link in the middle of the path (/lib -> usr/lib) must be
	// followed too, otherwise modern layouts are not readable.
	if got, want := readFile(t, fsys, "lib/x.txt"), "x content"; got != want {
		t.Errorf("lib/x.txt = %q, want %q", got, want)
	}

	// Lstat does not follow, ReadLink returns the target.
	li, err := fsys.ReadLink("link.txt")
	if err != nil {
		t.Fatalf("ReadLink: %v", err)
	}
	if li != "file.txt" {
		t.Errorf("ReadLink = %q, want file.txt", li)
	}
}

func TestWalkDirTree(t *testing.T) {
	fsys := openFS(t, standardImage(t))

	var got []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		got = append(got, p)
		if !d.IsDir() {
			if d.Name() == "file.txt" {
				if _, err := d.Info(); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir: %v", err)
	}

	want := []string{".", "file.txt", "lib", "link.txt", "sub", "sub/deep.txt", "usr", "usr/lib", "usr/lib/x.txt"}
	sort.Strings(got)
	if !equalStrings(got, want) {
		t.Errorf("walked %v, want %v", got, want)
	}
}

func TestCachesAvoidRepeatedReads(t *testing.T) {
	image := standardImage(t)
	counter := &countingReaderAt{r: bytes.NewReader(image)}
	r := io.NewSectionReader(counter, 0, int64(len(image)))
	fsys, err := ext4.NewFS(*r, nil)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}

	if _, err := fsys.ReadDir("sub"); err != nil {
		t.Fatal(err)
	}
	afterFirst := counter.Reads()
	if afterFirst == 0 {
		t.Fatal("first ReadDir did not read the volume")
	}
	if _, err := fsys.ReadDir("sub"); err != nil {
		t.Fatal(err)
	}
	if got := counter.Reads(); got != afterFirst {
		t.Errorf("second ReadDir read %d more blocks, want 0 (directory cache)", got-afterFirst)
	}

	if _, err := fsys.Open("sub/deep.txt"); err != nil {
		t.Fatal(err)
	}
	afterOpen := counter.Reads()
	if _, err := fsys.Open("sub/deep.txt"); err != nil {
		t.Fatal(err)
	}
	if got := counter.Reads(); got != afterOpen {
		t.Errorf("second Open read %d more blocks, want 0 (inode and directory cache)", got-afterOpen)
	}

	if _, err := fsys.Stat("file.txt"); err != nil {
		t.Fatal(err)
	}
	afterStat := counter.Reads()
	if _, err := fsys.Stat("file.txt"); err != nil {
		t.Fatal(err)
	}
	if got := counter.Reads(); got != afterStat {
		t.Errorf("second Stat read %d more blocks, want 0", got-afterStat)
	}
}

func TestConcurrentReaders(t *testing.T) {
	fsys := openFS(t, standardImage(t))

	files := map[string]string{
		"file.txt":      "hello ext4",
		"sub/deep.txt":  "deep content",
		"usr/lib/x.txt": "x content",
		"link.txt":      "hello ext4",
		"/sub/deep.txt": "deep content",
		"lib/x.txt":     "x content",
	}
	type job struct{ name, want string }
	var jobs []job
	for name, want := range files {
		jobs = append(jobs, job{name, want})
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		for _, j := range jobs {
			wg.Add(1)
			go func(j job) {
				defer wg.Done()
				for n := 0; n < 20; n++ {
					f, err := fsys.Open(j.name)
					if err != nil {
						errs <- err
						return
					}
					data, err := io.ReadAll(f)
					f.Close()
					if err != nil {
						errs <- err
						return
					}
					if string(data) != j.want {
						errs <- io.ErrUnexpectedEOF
						return
					}
				}
			}(j)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read: %v", err)
	}
}

func TestReadBufferSizes(t *testing.T) {
	image, size := bigFileImage(t, 64)
	fsys := openFS(t, image)

	f, err := fsys.Open("big.bin")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	whole, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if int64(len(whole)) != size {
		t.Fatalf("read %d bytes, want %d", len(whole), size)
	}

	for _, bufSize := range []int{1, 3, 7, 512, 4096, 4097, 1 << 20} {
		f, err := fsys.Open("big.bin")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		var got []byte
		buf := make([]byte, bufSize)
		for {
			n, err := f.Read(buf)
			got = append(got, buf[:n]...)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("buf %d: %v", bufSize, err)
			}
		}
		f.Close()
		if !bytes.Equal(got, whole) {
			t.Fatalf("buffer %d: data differs from the single read", bufSize)
		}
	}
}

func TestReadSparseAndPartialBlocks(t *testing.T) {
	b := newImageBuilder(8, 32)
	root := b.contig(1)
	b.writeDir(root, dirEnt{2, ".", 2}, dirEnt{2, "..", 2}, dirEnt{3, "sparse.bin", 1})

	a := b.contig(1)
	for i := range b.img[a*testBlockSize : (a+1)*testBlockSize] {
		b.img[a*testBlockSize+i] = 0xAA
	}
	c := b.contig(1)
	for i := range b.img[c*testBlockSize : (c+1)*testBlockSize] {
		b.img[c*testBlockSize+i] = 0xBB
	}
	inode := &ext4.Inode{Mode: 0x8000 | 0o644, SizeLo: uint32(2*testBlockSize + 100), Flags: ext4.EXTENTS_FL}
	setExtents(inode,
		ext4.Extent{Block: 0, Len: 1, StartLo: uint32(a)}, // logical 0
		// logical 1 is a hole
		ext4.Extent{Block: 2, Len: 1, StartLo: uint32(c)}, // logical 2
	)
	b.setInode(2, extentInode(0x4000|0o755, testBlockSize, root, 1))
	b.setInode(3, inode)

	fsys := openFS(t, b.finish())
	data := []byte(readFile(t, fsys, "sparse.bin"))
	if len(data) != 2*testBlockSize+100 {
		t.Fatalf("read %d bytes, want %d", len(data), 2*testBlockSize+100)
	}
	for i := 0; i < testBlockSize; i++ {
		if data[i] != 0xAA {
			t.Fatalf("block 0 byte %d = %#x, want 0xAA", i, data[i])
		}
	}
	for i := testBlockSize; i < 2*testBlockSize; i++ {
		if data[i] != 0 {
			t.Fatalf("hole byte %d = %#x, want 0", i, data[i])
		}
	}
	for i := 2 * testBlockSize; i < len(data); i++ {
		if data[i] != 0xBB {
			t.Fatalf("block 2 byte %d = %#x, want 0xBB", i, data[i])
		}
	}
}

func TestLargeDirectory(t *testing.T) {
	const files = 500
	fsys := openFS(t, largeDirImage(t, files))

	entries, err := fsys.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != files {
		t.Fatalf("listed %d entries, want %d", len(entries), files)
	}
	for _, want := range []string{"file00000", "file00250", "file00499"} {
		if got := readFile(t, fsys, want); got == "" {
			t.Errorf("%s is empty", want)
		}
	}
}

func TestNewFSRejectsUnsupportedLayouts(t *testing.T) {
	tests := []struct {
		name   string
		patch  func(image []byte)
		errSub string
	}{
		{
			name: "bigalloc",
			patch: func(image []byte) {
				// FeatureRoCompat at offset 0x64 of the super block.
				bits := bytesAt(image, 1024+0x64)
				putUint32(image, 1024+0x64, bits|ext4.FEATURE_RO_COMPAT_BIGALLOC)
			},
			errSub: "bigalloc",
		},
		{
			name: "inline data",
			patch: func(image []byte) {
				bits := bytesAt(image, 1024+0x60)
				putUint32(image, 1024+0x60, bits|ext4.FEATURE_INCOMPAT_INLINE_DATA)
			},
			errSub: "inline data",
		},
		{
			name: "block size above 64 KiB",
			patch: func(image []byte) {
				putUint32(image, 1024+0x18, 7) // LogBlockSize
			},
			errSub: "block size",
		},
		{
			name: "inode size below 128",
			patch: func(image []byte) {
				putUint16(image, 1024+0x58, 64) // InodeSize
			},
			errSub: "inode size",
		},
		{
			name: "more block groups than the volume holds",
			patch: func(image []byte) {
				putUint32(image, 1024+0x00, 1<<20) // InodeCount
				putUint32(image, 1024+0x28, 1)     // InodePerGroup
			},
			errSub: "Block/inode mismatch",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			image := standardImage(t)
			tt.patch(image)
			r := io.NewSectionReader(bytes.NewReader(image), 0, int64(len(image)))
			if _, err := ext4.NewFS(*r, nil); err == nil {
				t.Fatal("expected NewFS to reject the image")
			} else if !bytes.Contains([]byte(err.Error()), []byte(tt.errSub)) {
				t.Errorf("error %q does not mention %q", err, tt.errSub)
			}
		})
	}
}

func bytesAt(b []byte, off int) uint32 {
	return uint32(b[off]) | uint32(b[off+1])<<8 | uint32(b[off+2])<<16 | uint32(b[off+3])<<24
}

func putUint16(b []byte, off int, v uint16) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
}

func putUint32(b []byte, off int, v uint32) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
	b[off+2] = byte(v >> 16)
	b[off+3] = byte(v >> 24)
}
