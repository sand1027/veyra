package sstable

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// FormatVersion is written into the footer of every SSTable file, per
// docs/STORAGE_ENGINE_DESIGN.md §10.
const FormatVersion byte = 1

// footerSize is fixed: version(1) + indexOffset(8) + indexLength(8) +
// bloomOffset(8) + bloomLength(8) + whole-file checksum(4) = 37 bytes.
const footerSize = 1 + 8 + 8 + 8 + 8 + 4

type indexEntry struct {
	firstKey []byte
	offset   int64
	length   int64
}

// Writer builds one SSTable file. Entries must be added in strictly
// increasing (key ascending, sequence number descending) order — the
// same order Memtable's Iterator produces — since the on-disk format
// relies on sortedness for binary search over the index block and for
// correct multi-version representation.
type Writer struct {
	f      *os.File
	offset int64

	block      *blockBuilder
	blockFirst []byte
	index      []indexEntry
	bloomKeys  [][]byte
	haveLast   bool
	lastKey    []byte
	lastSeq    uint64
	blockSize  int
	entryCount int
}

// NewWriter creates a new SSTable file at path, truncating any
// existing file there (callers are responsible for using a fresh,
// unique path — the storage layer built on this package names files
// by a monotonically increasing file ID).
func NewWriter(path string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("sstable: creating %s: %w", path, err)
	}
	return &Writer{
		f:         f,
		block:     newBlockBuilder(),
		blockSize: DefaultBlockSize,
	}, nil
}

// Add appends one entry. tombstone and value are mutually exclusive in
// meaning (value is ignored/should be nil when tombstone is true).
func (w *Writer) Add(key []byte, seq uint64, value []byte, tombstone bool) error {
	if len(key) == 0 {
		return fmt.Errorf("sstable: entry key must not be empty")
	}
	if w.haveLast && CompositeCompare(w.lastKey, w.lastSeq, key, seq) >= 0 {
		return fmt.Errorf("sstable: entries must be added in strictly increasing (key asc, seq desc) order; got (%q,%d) after (%q,%d)", key, seq, w.lastKey, w.lastSeq)
	}

	if w.block.empty() {
		w.blockFirst = append([]byte(nil), key...)
	}
	w.block.add(key, seq, value, tombstone)
	w.bloomKeys = append(w.bloomKeys, append([]byte(nil), key...))
	w.lastKey = append([]byte(nil), key...)
	w.lastSeq = seq
	w.haveLast = true
	w.entryCount++

	if w.block.size() >= w.blockSize {
		if err := w.flushBlock(); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) flushBlock() error {
	if w.block.empty() {
		return nil
	}
	data := w.block.finish()
	n, err := w.f.Write(data)
	if err != nil {
		return fmt.Errorf("sstable: writing data block: %w", err)
	}
	w.index = append(w.index, indexEntry{
		firstKey: w.blockFirst,
		offset:   w.offset,
		length:   int64(n),
	})
	w.offset += int64(n)
	w.block = newBlockBuilder()
	w.blockFirst = nil
	return nil
}

// Finish writes the bloom filter block, index block, and footer, then
// fsyncs and closes the file. It returns the total entry count written
// (across all versions, not distinct keys) for the caller's statistics.
func (w *Writer) Finish() (int, error) {
	if err := w.flushBlock(); err != nil {
		return 0, err
	}

	bloom := newBloomFilter(len(w.bloomKeys), DefaultFalsePositiveRate)
	for _, k := range w.bloomKeys {
		bloom.add(k)
	}
	bloomBytes := bloom.serialize()
	bloomOffset := w.offset
	if _, err := w.f.Write(bloomBytes); err != nil {
		return 0, fmt.Errorf("sstable: writing bloom filter block: %w", err)
	}
	w.offset += int64(len(bloomBytes))
	bloomLength := int64(len(bloomBytes))

	indexBytes := encodeIndexBlock(w.index)
	indexOffset := w.offset
	if _, err := w.f.Write(indexBytes); err != nil {
		return 0, fmt.Errorf("sstable: writing index block: %w", err)
	}
	w.offset += int64(len(indexBytes))
	indexLength := int64(len(indexBytes))

	footer := make([]byte, 0, footerSize)
	footer = append(footer, FormatVersion)
	footer = appendInt64(footer, indexOffset)
	footer = appendInt64(footer, indexLength)
	footer = appendInt64(footer, bloomOffset)
	footer = appendInt64(footer, bloomLength)

	if _, err := w.f.Write(footer); err != nil {
		return 0, fmt.Errorf("sstable: writing footer body: %w", err)
	}

	// Whole-file checksum over everything written so far (data blocks +
	// bloom + index + footer body, excluding the checksum field itself),
	// per docs/STORAGE_ENGINE_DESIGN.md §9.1.
	if _, err := w.f.Seek(0, 0); err != nil {
		return 0, fmt.Errorf("sstable: seeking to compute whole-file checksum: %w", err)
	}
	fullContents := make([]byte, w.offset+int64(len(footer)))
	if _, err := io.ReadFull(w.f, fullContents); err != nil {
		return 0, fmt.Errorf("sstable: reading back contents to checksum: %w", err)
	}
	checksum := crc32Sum(fullContents)

	if _, err := w.f.Seek(0, 2); err != nil {
		return 0, fmt.Errorf("sstable: seeking to end to append checksum: %w", err)
	}
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], checksum)
	if _, err := w.f.Write(crcBuf[:]); err != nil {
		return 0, fmt.Errorf("sstable: writing footer checksum: %w", err)
	}

	if err := w.f.Sync(); err != nil {
		return 0, fmt.Errorf("sstable: fsync: %w", err)
	}
	if err := w.f.Close(); err != nil {
		return 0, fmt.Errorf("sstable: closing file: %w", err)
	}
	return w.entryCount, nil
}

// Abort discards a partially written SSTable (closes and removes the
// file), for use when the caller needs to bail out before Finish
// (e.g. the context was canceled mid-flush).
func (w *Writer) Abort() error {
	path := w.f.Name()
	w.f.Close()
	return os.Remove(path)
}

func encodeIndexBlock(entries []indexEntry) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(entries)))
	for _, e := range entries {
		buf = binary.AppendUvarint(buf, uint64(len(e.firstKey)))
		buf = append(buf, e.firstKey...)
		buf = binary.AppendUvarint(buf, uint64(e.offset))
		buf = binary.AppendUvarint(buf, uint64(e.length))
	}
	return buf
}

func decodeIndexBlock(data []byte) ([]indexEntry, error) {
	count, n := binary.Uvarint(data)
	if n <= 0 {
		return nil, fmt.Errorf("sstable: invalid index block header")
	}
	pos := n
	entries := make([]indexEntry, 0, count)
	for i := uint64(0); i < count; i++ {
		keyLen, n1 := binary.Uvarint(data[pos:])
		if n1 <= 0 {
			return nil, fmt.Errorf("sstable: invalid index entry key length")
		}
		pos += n1
		if keyLen > uint64(len(data)-pos) {
			return nil, fmt.Errorf("sstable: index entry key length exceeds buffer")
		}
		key := data[pos : pos+int(keyLen)]
		pos += int(keyLen)

		offset, n2 := binary.Uvarint(data[pos:])
		if n2 <= 0 {
			return nil, fmt.Errorf("sstable: invalid index entry offset")
		}
		pos += n2

		length, n3 := binary.Uvarint(data[pos:])
		if n3 <= 0 {
			return nil, fmt.Errorf("sstable: invalid index entry length")
		}
		pos += n3

		entries = append(entries, indexEntry{firstKey: key, offset: int64(offset), length: int64(length)})
	}
	return entries, nil
}

func appendInt64(buf []byte, v int64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(v))
	return append(buf, b[:]...)
}

// CompositeCompare mirrors memtable's (key asc, seq desc) ordering
// without creating a package dependency on internal/engine/memtable —
// the two packages are sibling layers of the storage engine and this
// comparator is a handful of lines, not worth coupling them over. It
// is exported so the engine/storage façade (which legitimately depends
// on both this package and memtable) can reuse the same ordering
// definition for its own merge logic (compaction) instead of
// duplicating it a third time.
func CompositeCompare(aKey []byte, aSeq uint64, bKey []byte, bSeq uint64) int {
	if c := bytes.Compare(aKey, bKey); c != 0 {
		return c
	}
	switch {
	case aSeq > bSeq:
		return -1
	case aSeq < bSeq:
		return 1
	default:
		return 0
	}
}
