package indexing

import (
	"bytes"
	"math/rand"
	"sort"
	"testing"

	"veyra/internal/engine/document"
)

func TestEncodeFieldValue_PreservesNumericOrder(t *testing.T) {
	values := []float64{-1000.5, -100, -1, 0, 0.5, 1, 100, 1000.25}
	var encoded [][]byte
	for _, v := range values {
		encoded = append(encoded, encodeFieldValue(nil, document.Float64(v), true))
	}
	for i := 1; i < len(encoded); i++ {
		if bytes.Compare(encoded[i-1], encoded[i]) >= 0 {
			t.Fatalf("encoding of %v is not strictly less than encoding of %v (byte order violated)", values[i-1], values[i])
		}
	}
}

func TestEncodeFieldValue_PreservesStringOrder(t *testing.T) {
	values := []string{"", "a", "aa", "ab", "b", "ba", "z"}
	var encoded [][]byte
	for _, v := range values {
		encoded = append(encoded, encodeFieldValue(nil, document.String(v), true))
	}
	for i := 1; i < len(encoded); i++ {
		if bytes.Compare(encoded[i-1], encoded[i]) >= 0 {
			t.Fatalf("encoding of %q is not strictly less than encoding of %q", values[i-1], values[i])
		}
	}
}

func TestEncodeFieldValue_StringWithEmbeddedNulSortsCorrectly(t *testing.T) {
	// "a\x00b" should still sort after "a" and before "ab" lexically
	// (standard byte-string ordering), and the escaping scheme must
	// preserve that.
	a := encodeFieldValue(nil, document.String("a"), true)
	aNulB := encodeFieldValue(nil, document.String("a\x00b"), true)
	ab := encodeFieldValue(nil, document.String("ab"), true)

	if bytes.Compare(a, aNulB) >= 0 {
		t.Error("expected encode(\"a\") < encode(\"a\\x00b\")")
	}
	if bytes.Compare(aNulB, ab) >= 0 {
		t.Error("expected encode(\"a\\x00b\") < encode(\"ab\")")
	}
}

func TestEncodeFieldValue_CrossTypeOrdering(t *testing.T) {
	// missing < null < false < true < number < string, per
	// docs/INDEXING_AND_AGGREGATION.md §1.5.
	missing := encodeFieldValue(nil, document.Value{}, false)
	null := encodeFieldValue(nil, document.Null(), true)
	f := encodeFieldValue(nil, document.Bool(false), true)
	tr := encodeFieldValue(nil, document.Bool(true), true)
	num := encodeFieldValue(nil, document.Int64(-999999), true) // even a very negative number sorts after any bool
	str := encodeFieldValue(nil, document.String(""), true)

	ordered := [][]byte{missing, null, f, tr, num, str}
	for i := 1; i < len(ordered); i++ {
		if bytes.Compare(ordered[i-1], ordered[i]) >= 0 {
			t.Fatalf("cross-type ordering violated at index %d", i)
		}
	}
}

func TestEncodeFieldValue_RandomizedOrderingMatchesNumericModel(t *testing.T) {
	// Property test: for a large random sample of float64 values,
	// the encoded byte order must exactly match numeric order.
	rng := rand.New(rand.NewSource(7))
	type pair struct {
		val     float64
		encoded []byte
	}
	var pairs []pair
	for i := 0; i < 2000; i++ {
		v := (rng.Float64() - 0.5) * 1e12
		pairs = append(pairs, pair{val: v, encoded: encodeFieldValue(nil, document.Float64(v), true)})
	}

	byVal := append([]pair(nil), pairs...)
	sort.Slice(byVal, func(i, j int) bool { return byVal[i].val < byVal[j].val })
	byEnc := append([]pair(nil), pairs...)
	sort.Slice(byEnc, func(i, j int) bool { return bytes.Compare(byEnc[i].encoded, byEnc[j].encoded) < 0 })

	for i := range byVal {
		if byVal[i].val != byEnc[i].val {
			t.Fatalf("sort order mismatch at position %d: by-value gives %v, by-encoding gives %v", i, byVal[i].val, byEnc[i].val)
		}
	}
}

func TestEncodeFieldValues_CompoundKeyOrdering(t *testing.T) {
	// Compound (status, age): same status groups together, ordered by
	// age within each group — independently reasoned expected order.
	d1 := mustDocFields(t, map[string]interface{}{"status": "active", "age": int64(30)})
	d2 := mustDocFields(t, map[string]interface{}{"status": "active", "age": int64(20)})
	d3 := mustDocFields(t, map[string]interface{}{"status": "inactive", "age": int64(5)})

	fields := []string{"status", "age"}
	e1 := EncodeFieldValues(d1, fields)
	e2 := EncodeFieldValues(d2, fields)
	e3 := EncodeFieldValues(d3, fields)

	// "active" < "inactive" lexically, so d1/d2 (active) must both sort
	// before d3 (inactive); within active, age 20 < age 30.
	if bytes.Compare(e2, e1) >= 0 {
		t.Error("expected (active,20) < (active,30)")
	}
	if bytes.Compare(e1, e3) >= 0 {
		t.Error("expected (active,30) < (inactive,5)")
	}
}

func mustDocFields(t *testing.T, fields map[string]interface{}) document.Document {
	t.Helper()
	if _, ok := fields["_id"]; !ok {
		fields["_id"] = document.NewID().String()
	}
	d, err := document.FromGoDocument(fields)
	if err != nil {
		t.Fatalf("building fixture document: %v", err)
	}
	return d
}

func TestEncodeEqualityPrefix_MatchesLeadingFieldsOnly(t *testing.T) {
	prefix, matched := EncodeEqualityPrefix(
		[]string{"status", "age", "country"},
		map[string]document.Value{"status": document.String("active"), "country": document.String("US")},
	)
	if matched != 1 {
		t.Fatalf("matched = %d, want 1 (only the leading field 'status' is constrained; 'age' is missing so matching must stop there even though 'country' is also present)", matched)
	}
	want := encodeFieldValue(nil, document.String("active"), true)
	if !bytes.Equal(prefix, want) {
		t.Errorf("prefix = %x, want %x", prefix, want)
	}
}
