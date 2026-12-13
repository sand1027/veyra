package document

import "testing"

// FuzzUnmarshal feeds arbitrary byte strings to Unmarshal. The only
// property under test is "never panics" — Unmarshal is explicitly
// allowed (expected) to return an error on malformed input, but must
// never crash the process that calls it (e.g. WAL/SSTable recovery in
// Milestone 3, which will call this on-disk data that could be
// corrupted). Run with: go test -fuzz=FuzzUnmarshal ./internal/engine/document
func FuzzUnmarshal(f *testing.F) {
	// Seed with valid encodings so the fuzzer starts from structurally
	// interesting inputs and mutates them, plus a few obviously-invalid
	// seeds.
	seedValues := []Value{
		Null(),
		Bool(true),
		Int64(-1),
		Float64(1.5),
		String("seed"),
		Array(Int64(1), String("x")),
	}
	for _, v := range seedValues {
		if enc, err := Marshal(v); err == nil {
			f.Add(enc)
		}
	}
	f.Add([]byte{})
	f.Add([]byte{FormatVersion})
	f.Add([]byte{0xFF, 0xFF, 0xFF})

	f.Fuzz(func(t *testing.T, data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Unmarshal panicked on input %x: %v", data, r)
			}
		}()
		_, _ = Unmarshal(data)
	})
}
