package ext4_test

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"testing"

	"github.com/masahiro331/go-ext4-filesystem/ext4"
)

// TestOpenPathForms checks that equivalent spellings of a path, including
// symbolic links on intermediate components, resolve to the same content.
func TestOpenPathForms(t *testing.T) {
	image := standardImage(t)
	r := io.NewSectionReader(bytes.NewReader(image), 0, int64(len(image)))
	fsys, err := ext4.NewFS(*r, nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) (string, error) {
		f, err := fsys.Open(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		return string(b), err
	}
	for _, name := range []string{
		"file.txt", "/file.txt", "link.txt", "/link.txt",
	} {
		got, err := read(name)
		if err != nil || got != "hello ext4" {
			t.Errorf("Open(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"lib/x.txt", "usr/lib/x.txt", "/lib/x.txt"} {
		got, err := read(name)
		if err != nil || got != "x content" {
			t.Errorf("Open(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"file.txt/x", "nothere", "sub/nothere", "lib/nothere"} {
		if _, err := fsys.Open(name); err == nil {
			t.Errorf("Open(%q) succeeded", name)
		}
	}
	if _, err := fsys.Open("file.txt/x"); err == nil || !isNotExist(err) {
		t.Errorf("Open through a file: %v", err)
	}
}

func isNotExist(err error) bool { return err != nil && errorsIs(err, fs.ErrNotExist) }

func errorsIs(err, target error) bool { return errors.Is(err, target) }
