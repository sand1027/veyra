package cdc

import (
	"encoding/binary"
	"fmt"

	"veyra/internal/engine/document"
)

// encode serializes evt for storage as a change-log entry's value.
// Seq is not included — it's recovered from the entry's key
// (changeLogKey/seqFromChangeLogKey) by the reader, so there is
// exactly one place a seq could ever disagree with itself.
func encode(evt Event) ([]byte, error) {
	buf := make([]byte, 0, 64)
	buf = append(buf, byte(opCode(evt.Op)))
	buf = appendString(buf, evt.Collection)
	buf = appendString(buf, evt.DocumentID)

	beforeBytes, err := encodeOptionalDocument(evt.Before)
	if err != nil {
		return nil, fmt.Errorf("cdc: encoding before-image: %w", err)
	}
	buf = appendBytes(buf, beforeBytes)

	afterBytes, err := encodeOptionalDocument(evt.After)
	if err != nil {
		return nil, fmt.Errorf("cdc: encoding after-image: %w", err)
	}
	buf = appendBytes(buf, afterBytes)

	var tsBuf [12]byte
	binary.BigEndian.PutUint64(tsBuf[0:8], uint64(evt.CommitTimestamp.Physical))
	binary.BigEndian.PutUint32(tsBuf[8:12], evt.CommitTimestamp.Logical)
	buf = append(buf, tsBuf[:]...)

	buf = binary.AppendUvarint(buf, evt.TxnID)
	return buf, nil
}

// decode is encode's inverse. seq is supplied separately (recovered
// from the entry's key by the caller) and set on the returned Event.
func decode(seq uint64, data []byte) (Event, error) {
	d := &decoder{buf: data}

	opByte, err := d.byte()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading op: %w", err)
	}
	op, ok := opFromCode(opByte)
	if !ok {
		return Event{}, fmt.Errorf("cdc: unknown op code %d", opByte)
	}

	collection, err := d.string()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading collection: %w", err)
	}
	docID, err := d.string()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading document id: %w", err)
	}

	beforeBytes, err := d.bytes()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading before-image: %w", err)
	}
	before, err := decodeOptionalDocument(beforeBytes)
	if err != nil {
		return Event{}, fmt.Errorf("cdc: decoding before-image: %w", err)
	}

	afterBytes, err := d.bytes()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading after-image: %w", err)
	}
	after, err := decodeOptionalDocument(afterBytes)
	if err != nil {
		return Event{}, fmt.Errorf("cdc: decoding after-image: %w", err)
	}

	tsBytes, err := d.fixed(12)
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading commit timestamp: %w", err)
	}
	ts := CommitTimestamp{
		Physical: int64(binary.BigEndian.Uint64(tsBytes[0:8])),
		Logical:  binary.BigEndian.Uint32(tsBytes[8:12]),
	}

	txnID, err := d.uvarint()
	if err != nil {
		return Event{}, fmt.Errorf("cdc: reading txn id: %w", err)
	}

	return Event{
		Seq:             seq,
		Collection:      collection,
		Op:              op,
		DocumentID:      docID,
		Before:          before,
		After:           after,
		CommitTimestamp: ts,
		TxnID:           txnID,
	}, nil
}

func opCode(op Op) byte {
	switch op {
	case OpInsert:
		return 1
	case OpUpdate:
		return 2
	case OpDelete:
		return 3
	default:
		return 0
	}
}

func opFromCode(b byte) (Op, bool) {
	switch b {
	case 1:
		return OpInsert, true
	case 2:
		return OpUpdate, true
	case 3:
		return OpDelete, true
	default:
		return "", false
	}
}

func encodeOptionalDocument(d *document.Document) ([]byte, error) {
	if d == nil {
		return nil, nil
	}
	return document.MarshalDocument(*d)
}

func decodeOptionalDocument(b []byte) (*document.Document, error) {
	if b == nil {
		return nil, nil
	}
	d, err := document.UnmarshalDocument(b)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func appendString(buf []byte, s string) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(s)))
	return append(buf, s...)
}

// appendBytes encodes b with a leading marker byte distinguishing nil
// (0, no length/data follows) from a present-but-possibly-empty slice
// (1, followed by length+data) — needed because Before/After are
// legitimately absent (not just zero-length) for insert/delete.
func appendBytes(buf []byte, b []byte) []byte {
	if b == nil {
		return append(buf, 0)
	}
	buf = append(buf, 1)
	buf = binary.AppendUvarint(buf, uint64(len(b)))
	return append(buf, b...)
}

type decoder struct {
	buf []byte
	pos int
}

func (d *decoder) byte() (byte, error) {
	if d.pos >= len(d.buf) {
		return 0, fmt.Errorf("cdc: unexpected end of buffer")
	}
	b := d.buf[d.pos]
	d.pos++
	return b, nil
}

func (d *decoder) fixed(n int) ([]byte, error) {
	if d.pos+n > len(d.buf) {
		return nil, fmt.Errorf("cdc: unexpected end of buffer")
	}
	b := d.buf[d.pos : d.pos+n]
	d.pos += n
	return b, nil
}

func (d *decoder) uvarint() (uint64, error) {
	v, n := binary.Uvarint(d.buf[d.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("cdc: invalid uvarint")
	}
	d.pos += n
	return v, nil
}

func (d *decoder) string() (string, error) {
	n, err := d.uvarint()
	if err != nil {
		return "", err
	}
	b, err := d.fixed(int(n))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (d *decoder) bytes() ([]byte, error) {
	marker, err := d.byte()
	if err != nil {
		return nil, err
	}
	if marker == 0 {
		return nil, nil
	}
	n, err := d.uvarint()
	if err != nil {
		return nil, err
	}
	b, err := d.fixed(int(n))
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), b...), nil
}
