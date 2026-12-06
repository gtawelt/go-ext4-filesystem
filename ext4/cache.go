package ext4

import (
	"container/list"
	"strconv"
	"sync"
)

// defaultInodeCacheSize is how many inodes a FileSystem keeps when the
// caller passes no cache. Directory walks and multi-file restores would
// otherwise re-read and re-parse every inode on every access.
const defaultInodeCacheSize = 1 << 13

// defaultDirCacheEntries bounds the cached directory listings (entries, not
// directories), so browsing a huge file system keeps a bounded footprint.
const defaultDirCacheEntries = 1 << 18

var (
	_ Cache[string, Inode] = &mockCache[string, Inode]{}
	_ Cache[string, any]   = &lruCache{}
)

type Cache[K comparable, V any] interface {
	// Add cache data
	Add(key K, value V) bool

	// Get returns key's value from the cache
	Get(key K) (value V, ok bool)
}

type mockCache[K string, V any] struct{}

func (c *mockCache[K, V]) Add(_ K, _ V) bool {
	return false
}

func (c *mockCache[K, V]) Get(_ K) (v V, evicted bool) {
	return
}

func inodeCacheKey(n int64) string {
	return "ext4:" + strconv.FormatInt(n, 10)
}

// lruCache is the inode cache used when NewFS is called without one. It is
// safe for concurrent use, so several readers can share one FileSystem.
type lruCache struct {
	mu    sync.Mutex
	max   int
	order *list.List               // front = most recently used
	items map[string]*list.Element // key -> element holding lruItem
}

type lruItem struct {
	key   string
	value any
}

func newLRUCache(max int) *lruCache {
	if max < 1 {
		max = 1
	}
	return &lruCache{
		max:   max,
		order: list.New(),
		items: make(map[string]*list.Element, max),
	}
}

func (c *lruCache) Add(key string, value any) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[key]; ok {
		el.Value.(*lruItem).value = value
		c.order.MoveToFront(el)
		return false
	}
	c.items[key] = c.order.PushFront(&lruItem{key: key, value: value})
	if c.order.Len() > c.max {
		oldest := c.order.Back()
		if oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(*lruItem).key)
		}
	}
	return true
}

func (c *lruCache) Get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*lruItem).value, true
}

// dirCache keeps the parsed entries of recent directories, keyed by inode.
// Open, Stat and ReadDir of entries in the same directory then reuse one
// listing instead of re-reading and re-parsing its blocks.
type dirCache struct {
	mu         sync.Mutex
	maxEntries int
	entries    int
	order      *list.List
	items      map[int64]*list.Element
}

type dirCacheItem struct {
	ino     int64
	entries []DirectoryEntry2
}

func newDirCache(maxEntries int) *dirCache {
	if maxEntries < 1 {
		maxEntries = 1
	}
	return &dirCache{
		maxEntries: maxEntries,
		order:      list.New(),
		items:      make(map[int64]*list.Element),
	}
}

func (c *dirCache) Get(ino int64) ([]DirectoryEntry2, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[ino]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*dirCacheItem).entries, true
}

func (c *dirCache) Add(ino int64, entries []DirectoryEntry2) {
	if len(entries) > c.maxEntries {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[ino]; ok {
		c.entries += len(entries) - len(el.Value.(*dirCacheItem).entries)
		el.Value.(*dirCacheItem).entries = entries
		c.order.MoveToFront(el)
	} else {
		c.items[ino] = c.order.PushFront(&dirCacheItem{ino: ino, entries: entries})
		c.entries += len(entries)
	}
	for c.entries > c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		item := oldest.Value.(*dirCacheItem)
		c.order.Remove(oldest)
		delete(c.items, item.ino)
		c.entries -= len(item.entries)
	}
}

// inodeCache is the default inode cache: an LRU keyed by inode number that
// stores shared, immutable *Inode values. Compared with the string-keyed
// Cache interface it needs no key formatting and no per-hit copies.
type inodeCache struct {
	mu    sync.Mutex
	max   int
	order *list.List
	items map[int64]*list.Element
}

type inodeCacheItem struct {
	ino   int64
	inode *Inode
}

func newInodeCache(max int) *inodeCache {
	if max < 1 {
		max = 1
	}
	return &inodeCache{max: max, order: list.New(), items: make(map[int64]*list.Element, max)}
}

func (c *inodeCache) Get(ino int64) (*Inode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[ino]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*inodeCacheItem).inode, true
}

func (c *inodeCache) Add(ino int64, inode *Inode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[ino]; ok {
		el.Value.(*inodeCacheItem).inode = inode
		c.order.MoveToFront(el)
		return
	}
	if c.order.Len() >= c.max {
		// Recycle the oldest element instead of allocating a new one.
		el := c.order.Back()
		item := el.Value.(*inodeCacheItem)
		delete(c.items, item.ino)
		item.ino, item.inode = ino, inode
		c.order.MoveToFront(el)
		c.items[ino] = el
		return
	}
	c.items[ino] = c.order.PushFront(&inodeCacheItem{ino: ino, inode: inode})
}
