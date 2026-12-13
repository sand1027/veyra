package wal

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// RecordType identifies what kind of mutation a Record represents.
// Milestone 3 only needs Put/Delete; transaction framing
// (TXN_BEGIN/COMMIT/ABORT per docs/STORAGE_ENGINE_DESIGN.md §2.2) is
// added in Milestone 8 as additional RecordType values, which this
// format accommodates without changing the record layout.
type RecordType uint8

const (
	RecordPut RecordType = iota + 1
	RecordDelete
)

func (t RecordType) String() string {
	switch t {
	case RecordPut:
		return "PUT"
	case RecordDelete:
		return "DELETE"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", uint8(t))
	}
}

// Record is one logical WAL entry.
type Record struct {
	LSN   uint64
	Type  RecordType
	Key   []byte
	Value []byte // unused (nil) for RecordDelete
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// encodeRecord produces the on-disk bytes for rec:
// [LSN(8)][Length(4)][CRC32C(4)][RecordType(1)][Payload], matching
// docs/STORAGE_ENGINE_DESIGN.md §2.2. Length and CRC32C cover
// (RecordType + Payload) only, not the LSN/Length fields themselves —
// exactly as specified there.
func encodeRecord(rec Record) ([]byte, error) {
	if len(rec.Key) == 0 {
		return nil, fmt.Errorf("wal: record key must not be empty")
	}

	body := make([]byte, 0, 1+5+len(rec.Key)+5+len(rec.Value))
	body = append(body, byte(rec.Type))
	body = binary.AppendUvarint(body, uint64(len(rec.Key)))
	body = append(body, rec.Key...)
	if rec.Type == RecordPut {
		body = binary.AppendUvarint(body, uint64(len(rec.Value)))
		body = append(body, rec.Value...)
	}

	checksum := crc32.Checksum(body, crc32cTable)

	out := make([]byte, 0, 8+4+4+len(body))
	var lsnBuf [8]byte
	binary.BigEndian.PutUint64(lsnBuf[:], rec.LSN)
	out = append(out, lsnBuf[:]...)

	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(body)))
	out = append(out, lenBuf[:]...)

	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], checksum)
	out = append(out, crcBuf[:]...)

	out = append(out, body...)
	return out, nil
}

// recordHeaderSize is the size of the fixed LSN+Length+CRC32C prefix,
// before RecordType/Payload.
const recordHeaderSize = 8 + 4 + 4

// decodeRecord decodes one record starting at buf[0], returning the
// record, the total number of bytes it consumed, and an error if buf
// does not contain a complete, checksum-valid record. It never panics:
// every slice access is bounds-checked first.
func decodeRecord(buf []byte) (Record, int, error) {
	if len(buf) < recordHeaderSize {
		return Record{}, 0, io.ErrUnexpectedEOF
	}
	lsn := binary.BigEndian.Uint64(buf[0:8])
	length := binary.BigEndian.Uint32(buf[8:12])
	wantCRC := binary.BigEndian.Uint32(buf[12:16])

	total := recordHeaderSize + int(length)
	if length == 0 || total < 0 || total > len(buf) {
		return Record{}, 0, io.ErrUnexpectedEOF
	}
	body := buf[recordHeaderSize:total]

	gotCRC := crc32.Checksum(body, crc32cTable)
	if gotCRC != wantCRC {
		return Record{}, 0, fmt.Errorf("wal: checksum mismatch at LSN %d (corrupt record)", lsn)
	}

	recType := RecordType(body[0])
	pos := 1
	key, n, err := readLenPrefixed(body[pos:])
	if err != nil {
		return Record{}, 0, fmt.Errorf("wal: decoding key: %w", err)
	}
	pos += n

	var value []byte
	switch recType {
	case RecordPut:
		value, n, err = readLenPrefixed(body[pos:])
		if err != nil {
			return Record{}, 0, fmt.Errorf("wal: decoding value: %w", err)
		}
		pos += n
	case RecordDelete:
		// no value
	default:
		return Record{}, 0, fmt.Errorf("wal: unknown record type %d", recType)
	}

	if pos != len(body) {
		return Record{}, 0, fmt.Errorf("wal: %d trailing byte(s) in record body", len(body)-pos)
	}

	return Record{LSN: lsn, Type: recType, Key: key, Value: value}, total, nil
}

func readLenPrefixed(buf []byte) ([]byte, int, error) {
	n, read := binary.Uvarint(buf)
	if read <= 0 {
		return nil, 0, fmt.Errorf("invalid length prefix")
	}
	if n > uint64(len(buf)-read) {
		return nil, 0, fmt.Errorf("declared length %d exceeds remaining bytes", n)
	}
	return buf[read : read+int(n)], read + int(n), nil
}

// readSegmentData reads a full segment file's raw bytes. Segment files
// are sized for this to be reasonable (bounded by DefaultSegmentSize);
// a streaming reader would be needed if segments were allowed to be
// much larger, which they are not in this implementation.
func readSegmentData(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// segmentScanInfo carries basic facts about a scanned segment file.
type segmentScanInfo struct {
	size int64
}

// scanSegment reads path from just after its 1-byte header, validating
// every record's checksum and LSN continuity. It returns:
//   - info: basic file stats.
//   - lastValidLSN: the LSN of the last record that validated cleanly
//     (0 if none).
//   - truncateAt: the byte offset (from the start of the file,
//     including the header) at which the file should be truncated to
//     discard a torn/corrupt tail, or -1 if the entire file is valid
//     through EOF and no truncation is needed.
func scanSegment(path string) (segmentScanInfo, uint64, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return segmentScanInfo{}, 0, -1, err
	}
	info := segmentScanInfo{size: int64(len(data))}

	if len(data) < 1 {
		return info, 0, 0, nil // empty/missing header: treat as fully torn, truncate to 0
	}
	if data[0] != FormatVersion {
		return info, 0, -1, fmt.Errorf("unsupported WAL format version %d", data[0])
	}

	pos := 1
	var lastValidLSN uint64
	haveLast := false

	for pos < len(data) {
		rec, n, err := decodeRecord(data[pos:])
		if err != nil {
			// Torn or corrupted record: everything from pos onward is
			// discarded. This is the recovery semantics described in
			// docs/STORAGE_ENGINE_DESIGN.md §8 (recovery flowchart): stop
			// at the first invalid record.
			return info, lastValidLSN, pos, nil
		}
		if haveLast && rec.LSN != lastValidLSN+1 {
			// LSN/Length header corruption not caught by the body CRC
			// (CRC covers RecordType+Payload only, per design) — treat
			// as corruption from this point on, same as a checksum
			// failure.
			return info, lastValidLSN, pos, nil
		}
		lastValidLSN = rec.LSN
		haveLast = true
		pos += n
	}

	return info, lastValidLSN, -1, nil
}
