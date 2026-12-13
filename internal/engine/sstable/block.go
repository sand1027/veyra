package sstable

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

const (
	entryFlagPut    byte = 0
	entryFlagDelete byte = 1
)

// DefaultBlockSize is the target uncompressed size of a data block
// before the writer rolls over to a new one, per
// docs/STORAGE_ENGINE_DESIGN.md §4.1.
const DefaultBlockSize = 4096

// encodeEntry appends one (key, seq, value, tombstone) entry to buf in
// the data block entry format:
// uvarint(keyLen) | key | uvarint(seq) | flag(1) | [uvarint(valueLen) | value]
func encodeEntry(buf []byte, key []byte, seq uint64, value []byte, tombstone bool) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(key)))
	buf = append(buf, key...)
	buf = binary.AppendUvarint(buf, seq)
	if tombstone {
		buf = append(buf, entryFlagDelete)
		return buf
	}
	buf = append(buf, entryFlagPut)
	buf = binary.AppendUvarint(buf, uint64(len(value)))
	buf = append(buf, value...)
	return buf
}

// blockEntry is one decoded entry from a data block.
type blockEntry struct {
	Key       []byte
	Seq       uint64
	Value     []byte
	Tombstone bool
}

// decodeEntry reads one entry starting at buf[0], returning it and the
// number of bytes consumed. Bounds-checked throughout; returns an
// error rather than panicking on truncated/malformed input, the same
// discipline as internal/engine/document's codec (this data ultimately
// comes from disk and must be assumed untrustworthy after a crash or
// media corruption).
func decodeEntry(buf []byte) (blockEntry, int, error) {
	keyLen, n1 := binary.Uvarint(buf)
	if n1 <= 0 || keyLen > uint64(len(buf)-n1) {
		return blockEntry{}, 0, fmt.Errorf("sstable: invalid entry key length")
	}
	pos := n1
	key := buf[pos : pos+int(keyLen)]
	pos += int(keyLen)

	seq, n2 := binary.Uvarint(buf[pos:])
	if n2 <= 0 {
		return blockEntry{}, 0, fmt.Errorf("sstable: invalid entry sequence number")
	}
	pos += n2

	if pos >= len(buf) {
		return blockEntry{}, 0, fmt.Errorf("sstable: truncated entry (missing flag byte)")
	}
	flag := buf[pos]
	pos++

	switch flag {
	case entryFlagDelete:
		return blockEntry{Key: key, Seq: seq, Tombstone: true}, pos, nil
	case entryFlagPut:
		valLen, n3 := binary.Uvarint(buf[pos:])
		if n3 <= 0 || valLen > uint64(len(buf)-pos-n3) {
			return blockEntry{}, 0, fmt.Errorf("sstable: invalid entry value length")
		}
		pos += n3
		value := buf[pos : pos+int(valLen)]
		pos += int(valLen)
		return blockEntry{Key: key, Seq: seq, Value: value}, pos, nil
	default:
		return blockEntry{}, 0, fmt.Errorf("sstable: unknown entry flag %d", flag)
	}
}

// blockBuilder accumulates entries for one data block.
type blockBuilder struct {
	buf   []byte
	count int
}

func newBlockBuilder() *blockBuilder {
	return &blockBuilder{buf: make([]byte, 0, DefaultBlockSize)}
}

func (b *blockBuilder) add(key []byte, seq uint64, value []byte, tombstone bool) {
	b.buf = encodeEntry(b.buf, key, seq, value, tombstone)
	b.count++
}

func (b *blockBuilder) size() int { return len(b.buf) }

func (b *blockBuilder) empty() bool { return b.count == 0 }

// finish returns the on-disk bytes for this block: entries followed by
// a 4-byte CRC32C checksum of the entries, matching
// docs/STORAGE_ENGINE_DESIGN.md §9.1's "verified on every block read"
// requirement (checked independently of the whole-file footer
// checksum, which only runs once at Open).
func (b *blockBuilder) finish() []byte {
	checksum := crc32.Checksum(b.buf, crc32cTable)
	out := make([]byte, len(b.buf)+4)
	copy(out, b.buf)
	binary.BigEndian.PutUint32(out[len(b.buf):], checksum)
	return out
}

// decodeBlock validates a block's checksum and returns its entries
// bytes (without the trailing checksum) for iteration.
func decodeBlock(raw []byte) ([]byte, error) {
	if len(raw) < 4 {
		return nil, fmt.Errorf("sstable: block too short to contain a checksum")
	}
	entries := raw[:len(raw)-4]
	wantCRC := binary.BigEndian.Uint32(raw[len(raw)-4:])
	gotCRC := crc32.Checksum(entries, crc32cTable)
	if gotCRC != wantCRC {
		return nil, fmt.Errorf("sstable: block checksum mismatch (corrupt data)")
	}
	return entries, nil
}

// blockIterator walks the decoded entries of one data block.
type blockIterator struct {
	data []byte
	pos  int
	cur  blockEntry
	err  error
}

func newBlockIterator(entries []byte) *blockIterator {
	return &blockIterator{data: entries}
}

func (it *blockIterator) Next() bool {
	if it.err != nil || it.pos >= len(it.data) {
		return false
	}
	entry, n, err := decodeEntry(it.data[it.pos:])
	if err != nil {
		it.err = err
		return false
	}
	it.cur = entry
	it.pos += n
	return true
}

func (it *blockIterator) Entry() blockEntry { return it.cur }
func (it *blockIterator) Err() error        { return it.err }
