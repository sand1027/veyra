package document

import (
	"encoding/binary"
	"fmt"
	"math"
)

// FormatVersion is the current binary serialization format version,
// written as the first byte of every Marshal output. Unmarshal rejects
// any version it does not understand, per
// docs/STORAGE_ENGINE_DESIGN.md §10's format-versioning requirement.
// Bump this and add a case to decodeEnvelope/encodeEnvelope (not an
// in-place reinterpretation of the old byte layout) whenever the wire
// format changes in a way that is not purely additive.
const FormatVersion byte = 1

// tag identifies the type of the value that follows it in the binary
// encoding.
type tag byte

const (
	tagNull tag = iota
	tagBoolFalse
	tagBoolTrue
	tagInt64
	tagFloat64
	tagString
	tagArray
	tagObject
)

// Marshal encodes v in Veyra's versioned binary document format:
// [1 byte format version][encoded value]. Any Value tree (not only
// Documents) can be marshaled, since the WAL and SSTable layers
// (Milestone 3) need to encode values that are not necessarily
// validated top-level documents (e.g. index entries).
func Marshal(v Value) ([]byte, error) {
	buf := make([]byte, 0, 64)
	buf = append(buf, FormatVersion)
	buf, err := encodeValue(buf, v)
	if err != nil {
		return nil, err
	}
	return buf, nil
}

// MarshalDocument encodes a Document the same way as Marshal.
func MarshalDocument(d Document) ([]byte, error) {
	return Marshal(d.Value())
}

// Unmarshal decodes bytes produced by Marshal back into a Value. It
// never panics, even on arbitrary/corrupted input: every read is
// bounds-checked and returns an error instead of indexing out of
// range. This matters beyond defensiveness in general — Milestone 3's
// crash-recovery path will call this on WAL/SSTable bytes that may be
// truncated or corrupted, and a panic there would take down recovery
// itself.
func Unmarshal(data []byte) (v Value, err error) {
	defer func() {
		// Defense in depth: if a bug in the decoder's bounds checking
		// ever lets a slice index panic through, convert it to an error
		// rather than letting it crash the caller (e.g. WAL replay).
		if r := recover(); r != nil {
			v, err = Value{}, fmt.Errorf("document: panic decoding value: %v", r)
		}
	}()

	if len(data) < 1 {
		return Value{}, fmt.Errorf("document: empty input")
	}
	version := data[0]
	if version != FormatVersion {
		return Value{}, fmt.Errorf("document: unsupported format version %d (this build supports %d)", version, FormatVersion)
	}
	dec := &decoder{buf: data, pos: 1}
	val, err := dec.decodeValue()
	if err != nil {
		return Value{}, err
	}
	if dec.pos != len(dec.buf) {
		return Value{}, fmt.Errorf("document: %d trailing byte(s) after decoded value", len(dec.buf)-dec.pos)
	}
	return val, nil
}

// UnmarshalDocument decodes bytes produced by MarshalDocument back into
// a validated Document.
func UnmarshalDocument(data []byte) (Document, error) {
	v, err := Unmarshal(data)
	if err != nil {
		return Document{}, err
	}
	obj, ok := v.AsObject()
	if !ok {
		return Document{}, fmt.Errorf("document: decoded value is not an object (got %s)", v.Kind())
	}
	return FromObject(obj)
}

func encodeValue(buf []byte, v Value) ([]byte, error) {
	switch v.kind {
	case KindNull:
		return append(buf, byte(tagNull)), nil
	case KindBool:
		if v.b {
			return append(buf, byte(tagBoolTrue)), nil
		}
		return append(buf, byte(tagBoolFalse)), nil
	case KindInt64:
		buf = append(buf, byte(tagInt64))
		return binary.AppendVarint(buf, v.i), nil
	case KindFloat64:
		buf = append(buf, byte(tagFloat64))
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], math.Float64bits(v.f))
		return append(buf, b[:]...), nil
	case KindString:
		buf = append(buf, byte(tagString))
		buf = binary.AppendUvarint(buf, uint64(len(v.s)))
		return append(buf, v.s...), nil
	case KindArray:
		buf = append(buf, byte(tagArray))
		buf = binary.AppendUvarint(buf, uint64(len(v.arr)))
		var err error
		for _, elem := range v.arr {
			buf, err = encodeValue(buf, elem)
			if err != nil {
				return nil, err
			}
		}
		return buf, nil
	case KindObject:
		buf = append(buf, byte(tagObject))
		fields := v.obj.Fields()
		buf = binary.AppendUvarint(buf, uint64(len(fields)))
		var err error
		for _, f := range fields {
			buf = binary.AppendUvarint(buf, uint64(len(f.Key)))
			buf = append(buf, f.Key...)
			buf, err = encodeValue(buf, f.Value)
			if err != nil {
				return nil, err
			}
		}
		return buf, nil
	default:
		return nil, fmt.Errorf("document: cannot encode unknown kind %d", v.kind)
	}
}

// decoder reads a value encoding with explicit bounds checking at every
// step; no method ever slices buf past len(buf).
type decoder struct {
	buf []byte
	pos int
}

func (d *decoder) readByte() (byte, error) {
	if d.pos >= len(d.buf) {
		return 0, fmt.Errorf("document: unexpected end of input at offset %d", d.pos)
	}
	b := d.buf[d.pos]
	d.pos++
	return b, nil
}

func (d *decoder) readBytes(n uint64) ([]byte, error) {
	if n > uint64(len(d.buf)-d.pos) {
		return nil, fmt.Errorf("document: declared length %d exceeds remaining input (%d bytes) at offset %d", n, len(d.buf)-d.pos, d.pos)
	}
	b := d.buf[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return b, nil
}

func (d *decoder) readUvarint() (uint64, error) {
	v, n := binary.Uvarint(d.buf[d.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("document: invalid or truncated uvarint at offset %d", d.pos)
	}
	d.pos += n
	return v, nil
}

func (d *decoder) readVarint() (int64, error) {
	v, n := binary.Varint(d.buf[d.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("document: invalid or truncated varint at offset %d", d.pos)
	}
	d.pos += n
	return v, nil
}

const maxDecodeCollection = 100_000_000 // sanity cap against a crafted huge length prefix

func (d *decoder) decodeValue() (Value, error) {
	b, err := d.readByte()
	if err != nil {
		return Value{}, err
	}
	switch tag(b) {
	case tagNull:
		return Null(), nil
	case tagBoolFalse:
		return Bool(false), nil
	case tagBoolTrue:
		return Bool(true), nil
	case tagInt64:
		i, err := d.readVarint()
		if err != nil {
			return Value{}, err
		}
		return Int64(i), nil
	case tagFloat64:
		raw, err := d.readBytes(8)
		if err != nil {
			return Value{}, err
		}
		bits := binary.BigEndian.Uint64(raw)
		return Float64(math.Float64frombits(bits)), nil
	case tagString:
		n, err := d.readUvarint()
		if err != nil {
			return Value{}, err
		}
		if n > maxDecodeCollection {
			return Value{}, fmt.Errorf("document: string length %d exceeds sanity limit", n)
		}
		raw, err := d.readBytes(n)
		if err != nil {
			return Value{}, err
		}
		return String(string(raw)), nil
	case tagArray:
		n, err := d.readUvarint()
		if err != nil {
			return Value{}, err
		}
		if n > maxDecodeCollection {
			return Value{}, fmt.Errorf("document: array length %d exceeds sanity limit", n)
		}
		items := make([]Value, 0, min64(n, 1024))
		for i := uint64(0); i < n; i++ {
			elem, err := d.decodeValue()
			if err != nil {
				return Value{}, err
			}
			items = append(items, elem)
		}
		return Array(items...), nil
	case tagObject:
		n, err := d.readUvarint()
		if err != nil {
			return Value{}, err
		}
		if n > maxDecodeCollection {
			return Value{}, fmt.Errorf("document: object field count %d exceeds sanity limit", n)
		}
		fields := make([]Field, 0, min64(n, 1024))
		for i := uint64(0); i < n; i++ {
			keyLen, err := d.readUvarint()
			if err != nil {
				return Value{}, err
			}
			if keyLen > maxDecodeCollection {
				return Value{}, fmt.Errorf("document: field key length %d exceeds sanity limit", keyLen)
			}
			keyRaw, err := d.readBytes(keyLen)
			if err != nil {
				return Value{}, err
			}
			val, err := d.decodeValue()
			if err != nil {
				return Value{}, err
			}
			fields = append(fields, Field{Key: string(keyRaw), Value: val})
		}
		obj, err := NewObject(fields...)
		if err != nil {
			return Value{}, fmt.Errorf("document: decoded object is invalid: %w", err)
		}
		return ObjectValue(obj), nil
	default:
		return Value{}, fmt.Errorf("document: unknown tag %d at offset %d", b, d.pos-1)
	}
}

func min64(a uint64, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
