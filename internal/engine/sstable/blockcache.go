package sstable

import (
	"container/list"
	"sync"
)

// DefaultBlockCacheBytes is a modest default (16 MiB) for local/dev use;
// production sizing is a server configuration concern layered on top
// (engine/storage), per docs/STORAGE_ENGINE_DESIGN.md §7.
const DefaultBlockCacheBytes = 16 * 1024 * 1024

type blockCacheKey struct {
	path   string
	offset int64
}

// BlockCache is an in-process LRU cache of decoded data blocks, keyed
// by (file path, block offset), shared across any number of Readers
// (docs/STORAGE_ENGINE_DESIGN.md §7: hot blocks, especially upper
// index/data levels, stay resident).
type BlockCache struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	ll       *list.List // front = most recently used
	items    map[blockCacheKey]*list.Element
}

type cacheEntry struct {
	key  blockCacheKey
	data []byte
}

// NewBlockCache creates an LRU cache with a byte budget of maxBytes
// (DefaultBlockCacheBytes if <= 0).
func NewBlockCache(maxBytes int64) *BlockCache {
	if maxBytes <= 0 {
		maxBytes = DefaultBlockCacheBytes
	}
	return &BlockCache{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[blockCacheKey]*list.Element),
	}
}

func (c *BlockCache) get(path string, offset int64) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := blockCacheKey{path, offset}
	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(elem)
	return elem.Value.(*cacheEntry).data, true
}

func (c *BlockCache) put(path string, offset int64, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := blockCacheKey{path, offset}
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		old := elem.Value.(*cacheEntry)
		c.curBytes += int64(len(data)) - int64(len(old.data))
		old.data = data
		c.evictLocked()
		return
	}

	elem := c.ll.PushFront(&cacheEntry{key: key, data: data})
	c.items[key] = elem
	c.curBytes += int64(len(data))
	c.evictLocked()
}

func (c *BlockCache) evictLocked() {
	for c.curBytes > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			return
		}
		entry := back.Value.(*cacheEntry)
		c.ll.Remove(back)
		delete(c.items, entry.key)
		c.curBytes -= int64(len(entry.data))
	}
}

// Len reports the number of cached blocks (for tests/metrics).
func (c *BlockCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
