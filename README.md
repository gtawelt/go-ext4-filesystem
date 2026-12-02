# go-ext4-filesystem 

go-ext4-filesystem is ext4 filesystem stream parser.  
This library implement io/fs interface. 


## Quick Start
```
func main() {
    f, err := os.Open("filesystem.ext4")
    if err != nil {
        log.Fatal(err)
    }
    filesize, err := f.Seek(0, io.SeekEnd)
    if err != nil {
        log.Fatal(err)
    }
    _, err = f.Seek(0, io.SeekStart)
    if err != nil {
        log.Fatal(err)
    }

    filesystem, err := ext4.NewFS(io.NewSectionReader(f,0, filesize), nil)
    if err != nil {
        log.Fatal(err)
    }
    
	fs.WalkDir(filesystem, "/", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return xerrors.Errorf("file walk error: %w", err)
		}
		if d.IsDir() {
			return nil
		}

		fmt.Println(path)
		if path == "/usr/lib/os-release" {
			of, _ := os.Create("os-release")
			defer of.Close()

			sf, err := filesystem.Open(path)
			if err != nil {
				return err
			}
			io.Copy(of, sf)
		}
		return nil
	})
}

```

## Behaviour

- Read-only: the reader never writes to the volume.
- Symbolic links are followed, also on intermediate path components
  (`/lib` -> `usr/lib` works). `Lstat` and `ReadLink` do not follow the last
  component.
- Sparse files and unwritten extents read as zeros.
- `NewFS` validates the super block against the volume (block size, inode
  size, block group counts, group descriptor table) and refuses layouts that
  would be read incorrectly: bigalloc, inline data, compressed file systems
  and external journal devices.
- Extent trees, hash-tree directories and directory entries are parsed with
  explicit bounds, so a corrupt or crafted image yields an error instead of a
  panic, an endless loop or an unbounded allocation.
- `NewFS` without a cache installs a bounded inode cache and a bounded
  directory cache; both are safe for concurrent readers, and files opened
  from one file system can be read from several goroutines.
- A file keeps only its extent list (extent based files) or a few indirect
  blocks (ext2/3 block addressing) in memory, not one map entry per block.
