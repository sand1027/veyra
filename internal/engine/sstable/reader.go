package sstable

import (
	"encoding/binary"
	"fmt"
	"os"
)

// Reader provides read access to one SSTable file. Open verifies the
// whole-file checksum once (docs/STORAGE_ENGINE_DESIGN.md §9.1); every
// individual block read afterward is independently checksum-verified
// again via decodeBlock, so a reader that somehow retains a Reader
// across underlying file corruption (e.g. a concurrent process
// truncating the file, not a normal scenario) still cannot be served
// corrupt data silently.
type Reader struct {
	f     *os.File
	path  string
	index []indexEntry
	bloom *bloomFilter
	cache *BlockCache // may be nil (no caching)
}

// OpenOptions configures Open.
type OpenOptions struct {
	// Cache, if non-nil, is used to cache decoded data blocks across
	// reads (docs/STORAGE_ENGINE_DESIGN.md §7). Multiple Readers may
	// share one BlockCache.
	Cache *BlockCache
}

// Open opens path, verifies its whole-file checksum, and loads its
// index and bloom filter into memory (both are small relative to the
// data blocks, which stay on disk and are read on demand).
func Open(path string, opts OpenOptions) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("sstable: opening %s: %w", path, err)
	}

	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("sstable: stat %s: %w", path, err)
	}
	if info.Size() < footerSize {
		f.Close()
		return nil, fmt.Errorf("sstable: %s is too small to be a valid SSTable (%d bytes)", path, info.Size())
	}

	data := make([]byte, info.Size())
	if _, err := f.ReadAt(data, 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("sstable: reading %s: %w", path, err)
	}

	footerStart := len(data) - footerSize
	footer := data[footerStart:]
	version := footer[0]
	if version != FormatVersion {
		f.Close()
		return nil, fmt.Errorf("sstable: %s has unsupported format version %d", path, version)
	}
	indexOffset := int64(binary.BigEndian.Uint64(footer[1:9]))
	indexLength := int64(binary.BigEndian.Uint64(footer[9:17]))
	bloomOffset := int64(binary.BigEndian.Uint64(footer[17:25]))
	bloomLength := int64(binary.BigEndian.Uint64(footer[25:33]))
	wantChecksum := binary.BigEndian.Uint32(footer[33:37])

	gotChecksum := crc32Sum(data[:len(data)-4])
	if gotChecksum != wantChecksum {
		f.Close()
		return nil, fmt.Errorf("sstable: %s failed whole-file checksum verification (corrupt file)", path)
	}

	if bloomOffset < 0 || bloomOffset+bloomLength > int64(footerStart) ||
		indexOffset < 0 || indexOffset+indexLength > int64(footerStart) {
		f.Close()
		return nil, fmt.Errorf("sstable: %s has out-of-range footer offsets", path)
	}

	bloom, err := deserializeBloomFilter(data[bloomOffset : bloomOffset+bloomLength])
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("sstable: %s: %w", path, err)
	}

	index, err := decodeIndexBlock(data[indexOffset : indexOffset+indexLength])
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("sstable: %s: %w", path, err)
	}

	return &Reader{f: f, path: path, index: index, bloom: bloom, cache: opts.Cache}, nil
}

// Close releases the underlying file handle.
func (r *Reader) Close() error {
	return r.f.Close()
}

// Path returns the file path this Reader was opened from (used as the
// BlockCache key namespace).
func (r *Reader) Path() string { return r.path }

// MayContainKey reports whether key could possibly be present,
// consulting the bloom filter. false is a definitive "not present";
// true means "maybe" (Get must still check the actual block).
func (r *Reader) MayContainKey(key []byte) bool {
	return r.bloom.mayContain(key)
}

// Get returns the newest entry for key (highest sequence number), or
// (zero, false, nil) if key is definitely absent. An error is only
// returned for actual I/O or corruption failures, never for "not
// found".
func (r *Reader) Get(key []byte) (blockEntry, bool, error) {
	return r.getFiltered(key, func(uint64) bool { return true })
}

// GetAtOrBelow returns the newest entry for key with sequence number
// <= maxSeq — the value visible to a reader holding a snapshot at
// maxSeq. Used by Milestone 8's transaction manager for
// snapshot-isolated reads that might need a version older than this
// table's latest, per docs/STORAGE_ENGINE_DESIGN.md §9.3 (the same
// snapshot-filtering concept memtable.Memtable.GetAtOrBelow already
// implements, now extended to SSTables since a snapshot read must
// check every source uniformly).
func (r *Reader) GetAtOrBelow(key []byte, maxSeq uint64) (blockEntry, bool, error) {
	return r.getFiltered(key, func(seq uint64) bool { return seq <= maxSeq })
}

func (r *Reader) getFiltered(key []byte, seqOK func(uint64) bool) (blockEntry, bool, error) {
	if !r.bloom.mayContain(key) {
		return blockEntry{}, false, nil
	}

	blockIdx := r.findBlockFor(key)
	if blockIdx < 0 {
		return blockEntry{}, false, nil
	}

	entries, err := r.readBlock(blockIdx)
	if err != nil {
		return blockEntry{}, false, err
	}

	it := newBlockIterator(entries)
	var best blockEntry
	found := false
	for it.Next() {
		e := it.Entry()
		if string(e.Key) == string(key) && seqOK(e.Seq) {
			if !found || e.Seq > best.Seq {
				best = e
				found = true
			}
		}
	}
	if it.Err() != nil {
		return blockEntry{}, false, fmt.Errorf("sstable: decoding block %d in %s: %w", blockIdx, r.path, it.Err())
	}
	return best, found, nil
}

// findBlockFor returns the index of the block that could contain key
// (the last block whose firstKey is <= key), or -1 if key is before
// every block's first key.
func (r *Reader) findBlockFor(key []byte) int {
	lo, hi := 0, len(r.index)-1
	result := -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if string(r.index[mid].firstKey) <= string(key) {
			result = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return result
}

func (r *Reader) readBlock(idx int) ([]byte, error) {
	entry := r.index[idx]

	if r.cache != nil {
		if cached, ok := r.cache.get(r.path, entry.offset); ok {
			return cached, nil
		}
	}

	raw := make([]byte, entry.length)
	if _, err := r.f.ReadAt(raw, entry.offset); err != nil {
		return nil, fmt.Errorf("sstable: reading block at offset %d: %w", entry.offset, err)
	}
	decoded, err := decodeBlock(raw)
	if err != nil {
		return nil, err
	}

	if r.cache != nil {
		r.cache.put(r.path, entry.offset, decoded)
	}
	return decoded, nil
}

// Iterator walks every entry in the SSTable in (key asc, seq desc)
// order, across all blocks.
type Iterator struct {
	r       *Reader
	blockIx int
	blkIter *blockIterator
	err     error
}

// NewIterator returns an Iterator positioned before the first entry.
func (r *Reader) NewIterator() *Iterator {
	return &Iterator{r: r, blockIx: -1}
}

func (it *Iterator) Next() bool {
	for {
		if it.blkIter != nil {
			if it.blkIter.Next() {
				return true
			}
			if it.blkIter.Err() != nil {
				it.err = it.blkIter.Err()
				return false
			}
		}
		it.blockIx++
		if it.blockIx >= len(it.r.index) {
			return false
		}
		entries, err := it.r.readBlock(it.blockIx)
		if err != nil {
			it.err = err
			return false
		}
		it.blkIter = newBlockIterator(entries)
	}
}

func (it *Iterator) Entry() blockEntry { return it.blkIter.Entry() }
func (it *Iterator) Err() error        { return it.err }

// EntryCount returns the total number of blocks in the table (for
// statistics/testing).
func (r *Reader) BlockCount() int { return len(r.index) }
