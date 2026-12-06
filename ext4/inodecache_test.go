package ext4

import "testing"

func TestInodeCacheEvictsOldestAndKeepsRecent(t *testing.T) {
	c := newInodeCache(2)
	a, b, d := &Inode{Mode: 1}, &Inode{Mode: 2}, &Inode{Mode: 3}
	c.Add(1, a)
	c.Add(2, b)
	if got, ok := c.Get(1); !ok || got != a { // 1 becomes most recent
		t.Fatalf("Get(1) = %v, %v", got, ok)
	}
	c.Add(3, d) // evicts 2
	if _, ok := c.Get(2); ok {
		t.Fatal("inode 2 should have been evicted")
	}
	if got, ok := c.Get(1); !ok || got != a {
		t.Fatal("inode 1 should still be cached")
	}
	if got, ok := c.Get(3); !ok || got != d {
		t.Fatal("inode 3 should be cached")
	}
	c.Add(3, a) // overwrite
	if got, _ := c.Get(3); got != a {
		t.Fatal("overwrite lost")
	}
	if len(c.items) != 2 || c.order.Len() != 2 {
		t.Fatalf("size %d/%d", len(c.items), c.order.Len())
	}
}
