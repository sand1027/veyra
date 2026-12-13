package document

import (
	"math"
	"testing"
)

func TestMarshalUnmarshal_RoundTrip_AllKinds(t *testing.T) {
	nested, _ := NewObject(Field{"inner", String("value")})
	cases := map[string]Value{
		"null":    Null(),
		"true":    Bool(true),
		"false":   Bool(false),
		"zero":    Int64(0),
		"neg":     Int64(-12345),
		"maxint":  Int64(math.MaxInt64),
		"minint":  Int64(math.MinInt64),
		"float":   Float64(3.14159),
		"negzero": Float64(math.Copysign(0, -1)),
		"empty":   String(""),
		"unicode": String("héllo wörld 日本語 🎉"),
		"array":   Array(Int64(1), String("x"), Bool(false), Null()),
		"nested":  ObjectValue(nested),
		"emptyarr": Array(),
	}

	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			encoded, err := Marshal(v)
			if err != nil {
				t.Fatalf("Marshal() error: %v", err)
			}
			if encoded[0] != FormatVersion {
				t.Errorf("encoded[0] = %d, want FormatVersion %d", encoded[0], FormatVersion)
			}
			decoded, err := Unmarshal(encoded)
			if err != nil {
				t.Fatalf("Unmarshal() error: %v", err)
			}
			if !v.Equal(decoded) {
				t.Errorf("round-trip mismatch: got %+v, want %+v", decoded, v)
			}
		})
	}
}

func TestMarshalUnmarshal_Document_RoundTrip(t *testing.T) {
	profile, _ := NewObject(Field{"country", String("US")}, Field{"age", Int64(30)})
	d, err := NewDocument(
		Field{"_id", String(NewID().String())},
		Field{"name", String("Alex")},
		Field{"profile", ObjectValue(profile)},
		Field{"tags", Array(String("vip"), String("beta"))},
	)
	if err != nil {
		t.Fatalf("NewDocument() error: %v", err)
	}

	encoded, err := MarshalDocument(d)
	if err != nil {
		t.Fatalf("MarshalDocument() error: %v", err)
	}
	decoded, err := UnmarshalDocument(encoded)
	if err != nil {
		t.Fatalf("UnmarshalDocument() error: %v", err)
	}
	if !d.Equal(decoded) {
		t.Fatalf("document round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded, d)
	}
}

func TestUnmarshal_RejectsEmptyInput(t *testing.T) {
	if _, err := Unmarshal(nil); err == nil {
		t.Fatal("Unmarshal(nil) succeeded, want error")
	}
}

func TestUnmarshal_RejectsUnsupportedVersion(t *testing.T) {
	data := []byte{FormatVersion + 1, byte(tagNull)}
	if _, err := Unmarshal(data); err == nil {
		t.Fatal("Unmarshal() succeeded with an unsupported format version, want error")
	}
}

func TestUnmarshal_RejectsUnknownTag(t *testing.T) {
	data := []byte{FormatVersion, 0xFF}
	if _, err := Unmarshal(data); err == nil {
		t.Fatal("Unmarshal() succeeded with an unknown tag byte, want error")
	}
}

func TestUnmarshal_RejectsTruncatedInput(t *testing.T) {
	v, _ := NewObject(Field{"a", String("a reasonably long string value")})
	full, err := Marshal(ObjectValue(v))
	if err != nil {
		t.Fatalf("Marshal() error: %v", err)
	}

	// Truncate at every possible byte boundary; every prefix shorter than
	// the full encoding must fail to decode, never panic and never
	// succeed with a wrong answer.
	for n := 0; n < len(full); n++ {
		if _, err := Unmarshal(full[:n]); err == nil {
			t.Errorf("Unmarshal() of a %d-byte prefix (full length %d) succeeded, want error", n, len(full))
		}
	}
}

func TestUnmarshal_RejectsTrailingGarbage(t *testing.T) {
	encoded, _ := Marshal(Int64(1))
	withGarbage := append(encoded, 0xDE, 0xAD)
	if _, err := Unmarshal(withGarbage); err == nil {
		t.Fatal("Unmarshal() succeeded with trailing garbage bytes, want error")
	}
}

func TestUnmarshal_RejectsDuplicateKeysInEncodedObject(t *testing.T) {
	// Hand-craft an encoded object with a duplicate key, bypassing
	// NewObject's own validation, to verify the decoder independently
	// rejects structurally invalid input rather than trusting the bytes.
	var buf []byte
	buf = append(buf, FormatVersion, byte(tagObject))
	buf = appendUvarint(buf, 2) // field count
	buf = appendField(buf, "a", Int64(1))
	buf = appendField(buf, "a", Int64(2))

	if _, err := Unmarshal(buf); err == nil {
		t.Fatal("Unmarshal() succeeded decoding an object with duplicate keys, want error")
	}
}

func appendField(buf []byte, key string, v Value) []byte {
	buf = appendUvarint(buf, uint64(len(key)))
	buf = append(buf, key...)
	encodedVal, _ := encodeValue(nil, v)
	return append(buf, encodedVal...)
}

func appendUvarint(buf []byte, v uint64) []byte {
	var tmp [10]byte
	n := 0
	for v >= 0x80 {
		tmp[n] = byte(v) | 0x80
		v >>= 7
		n++
	}
	tmp[n] = byte(v)
	n++
	return append(buf, tmp[:n]...)
}

func TestUnmarshal_NeverPanics_OnRandomBytes(t *testing.T) {
	// Deterministic pseudo-random fuzz pass, independent of
	// `go test -fuzz` (see codec_fuzz_test.go for the native fuzz
	// target) so this always runs as part of the normal test suite.
	rng := newLCG(12345)
	for i := 0; i < 20000; i++ {
		n := int(rng.next() % 64)
		data := make([]byte, n)
		for j := range data {
			data[j] = byte(rng.next())
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Unmarshal panicked on random input %x: %v", data, r)
				}
			}()
			_, _ = Unmarshal(data)
		}()
	}
}

// lcg is a tiny deterministic pseudo-random generator so the fuzz-style
// test above is fully reproducible across runs without needing
// math/rand's global state or a non-deterministic seed.
type lcg struct{ state uint64 }

func newLCG(seed uint64) *lcg { return &lcg{state: seed} }

func (l *lcg) next() uint64 {
	// Numerical Recipes LCG constants.
	l.state = l.state*6364136223846793005 + 1442695040888963407
	return l.state
}
