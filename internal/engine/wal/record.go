package wal

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// RecordType identifies what kind of mutation a Record represents.
// RecordTxnBegin/Commit/Abort were added in Milestone 8 — anticipated
// by Milestone 3's design (docs/STORAGE_ENGINE_DESIGN.md §2.2) but not
// implemented until the transaction manager needed them. Adding them
// required bumping FormatVersion (1 -> 2): the body layout gained a
// TxnID field on every record, not something the old layout could
// represent without this. No in-place reinterpretation of old bytes —
// version 1 files are simply not readable by this build, consistent
// with the "explicit offline migration, not silent reinterpretation"
// rule in docs/STORAGE_ENGINE_DESIGN.md §10 (no migration tool exists
// because no version-1 data has ever been deployed outside this
// project's own tests).
type RecordType uint8

const (
	RecordPut RecordType = iota + 1
	RecordDelete
	RecordTxnBegin
	RecordTxnCommit
	RecordTxnAbort
)

func (t RecordType) String() string {
	switch t {
	case RecordPut:
		return "PUT"
	case RecordDelete:
		return "DELETE"
	case RecordTxnBegin:
		return "TXN_BEGIN"
	case RecordTxnCommit:
		return "TXN_COMMIT"
	case RecordTxnAbort:
		return "TXN_ABORT"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", uint8(t))
	}
}

// Record is one logical WAL entry.
type Record struct {
	LSN  uint64
	Type RecordType
	// TxnID identifies the transaction this record belongs to: the LSN
	// of that transaction's own TXN_BEGIN record (which is also itself
	// tagged with that same TxnID). 0 means "not part of an explicit
	// multi-op transaction" — a plain Append call is still, formally,
	// its own trivially-committed one-record transaction per
	// docs/TRANSACTIONS_AND_CONCURRENCY.md §1, it just never needed a
	// separate begin/commit pair to say so before Milestone 8.
	TxnID uint64
	Key   []byte
	Value []byte // unused (nil) for RecordDelete and the TXN_* types
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// encodeRecord produces the on-disk bytes for rec:
// [LSN(8)][Length(4)][CRC32C(4)][RecordType(1)][TxnID uvarint][Payload],
// matching docs/STORAGE_ENGINE_DESIGN.md §2.2. Length and CRC32C cover
// everything from RecordType onward, not the LSN/Length fields
// themselves — exactly as specified there. Payload is empty for the
// TXN_* types (they only carry TxnID, no key/value); Put/Delete
// require a non-empty key, same as before Milestone 8.
func encodeRecord(rec Record) ([]byte, error) {
	switch rec.Type {
	case RecordPut, RecordDelete:
		if len(rec.Key) == 0 {
			return nil, fmt.Errorf("wal: record key must not be empty")
		}
	case RecordTxnBegin, RecordTxnCommit, RecordTxnAbort:
		// no key/value
	default:
		return nil, fmt.Errorf("wal: unknown record type %d", rec.Type)
	}

	body := make([]byte, 0, 1+5+5+len(rec.Key)+5+len(rec.Value))
	body = append(body, byte(rec.Type))
	body = binary.AppendUvarint(body, rec.TxnID)
	switch rec.Type {
	case RecordPut:
		body = binary.AppendUvarint(body, uint64(len(rec.Key)))
		body = append(body, rec.Key...)
		body = binary.AppendUvarint(body, uint64(len(rec.Value)))
		body = append(body, rec.Value...)
	case RecordDelete:
		body = binary.AppendUvarint(body, uint64(len(rec.Key)))
		body = append(body, rec.Key...)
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

	if len(body) < 1 {
		return Record{}, 0, fmt.Errorf("wal: empty record body")
	}
	recType := RecordType(body[0])
	pos := 1

	txnID, n := binary.Uvarint(body[pos:])
	if n <= 0 {
		return Record{}, 0, fmt.Errorf("wal: decoding txn id: invalid uvarint")
	}
	pos += n

	var key, value []byte
	var err error
	switch recType {
	case RecordPut:
		key, n, err = readLenPrefixed(body[pos:])
		if err != nil {
			return Record{}, 0, fmt.Errorf("wal: decoding key: %w", err)
		}
		pos += n
		value, n, err = readLenPrefixed(body[pos:])
		if err != nil {
			return Record{}, 0, fmt.Errorf("wal: decoding value: %w", err)
		}
		pos += n
	case RecordDelete:
		key, n, err = readLenPrefixed(body[pos:])
		if err != nil {
			return Record{}, 0, fmt.Errorf("wal: decoding key: %w", err)
		}
		pos += n
	case RecordTxnBegin, RecordTxnCommit, RecordTxnAbort:
		// no key/value
	default:
		return Record{}, 0, fmt.Errorf("wal: unknown record type %d", recType)
	}

	if pos != len(body) {
		return Record{}, 0, fmt.Errorf("wal: %d trailing byte(s) in record body", len(body)-pos)
	}

	return Record{LSN: lsn, Type: recType, TxnID: txnID, Key: key, Value: value}, total, nil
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
