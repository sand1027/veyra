package document

import (
	"fmt"
	"strings"
	"testing"
)

func TestNewDocument_RequiresID(t *testing.T) {
	_, err := NewDocument(Field{"name", String("alex")})
	if err == nil {
		t.Fatal("NewDocument() succeeded without _id, want error")
	}
}

func TestNewDocument_RejectsNonStringID(t *testing.T) {
	_, err := NewDocument(Field{"_id", Int64(123)})
	if err == nil {
		t.Fatal("NewDocument() succeeded with non-string _id, want error")
	}
}

func TestNewDocument_RejectsEmptyID(t *testing.T) {
	_, err := NewDocument(Field{"_id", String("")})
	if err == nil {
		t.Fatal("NewDocument() succeeded with empty _id, want error")
	}
}

func TestNewDocument_Valid(t *testing.T) {
	id := NewID().String()
	d, err := NewDocument(Field{"_id", String(id)}, Field{"name", String("alex")})
	if err != nil {
		t.Fatalf("NewDocument() error: %v", err)
	}
	if d.ID() != id {
		t.Errorf("ID() = %q, want %q", d.ID(), id)
	}
}

func TestDocument_Get_NestedPaths(t *testing.T) {
	profile, _ := NewObject(Field{"country", String("US")})
	tags := Array(String("vip"), String("beta"))
	d, err := NewDocument(
		Field{"_id", String(NewID().String())},
		Field{"profile", ObjectValue(profile)},
		Field{"tags", tags},
	)
	if err != nil {
		t.Fatalf("NewDocument() error: %v", err)
	}

	v, ok := d.Get("profile.country")
	if !ok {
		t.Fatal("Get(\"profile.country\") not found")
	}
	if s, _ := v.AsString(); s != "US" {
		t.Errorf("profile.country = %q, want US", s)
	}

	v, ok = d.Get("tags.1")
	if !ok {
		t.Fatal("Get(\"tags.1\") not found")
	}
	if s, _ := v.AsString(); s != "beta" {
		t.Errorf("tags.1 = %q, want beta", s)
	}

	if _, ok := d.Get("profile.zip"); ok {
		t.Error("Get(\"profile.zip\") found, want not found")
	}
	if _, ok := d.Get("tags.99"); ok {
		t.Error("Get(\"tags.99\") (out of range) found, want not found")
	}
	if _, ok := d.Get("name.first"); ok {
		t.Error("Get() indexing into a non-existent field path should not be found")
	}
}

func TestDocument_Validate_RejectsExcessiveNesting(t *testing.T) {
	// Build a chain of nested objects deeper than MaxNestingDepth.
	inner := Int64(1)
	for i := 0; i < MaxNestingDepth+10; i++ {
		obj, err := NewObject(Field{"n", inner})
		if err != nil {
			t.Fatalf("building nested fixture: %v", err)
		}
		inner = ObjectValue(obj)
	}
	topObj, _ := inner.AsObject()
	topObjWithID, err := topObj.With("_id", String(NewID().String()))
	if err != nil {
		t.Fatalf("With(_id): %v", err)
	}

	_, err = FromObject(topObjWithID)
	if err == nil {
		t.Fatal("FromObject() succeeded on a document exceeding MaxNestingDepth, want error")
	}
	if !strings.Contains(err.Error(), "nesting depth") {
		t.Errorf("error = %v, want a nesting-depth error", err)
	}
}

func TestDocument_Validate_AcceptsDeepButWithinLimitNesting(t *testing.T) {
	inner := Int64(1)
	for i := 0; i < MaxNestingDepth-10; i++ {
		obj, err := NewObject(Field{"n", inner})
		if err != nil {
			t.Fatalf("building nested fixture: %v", err)
		}
		inner = ObjectValue(obj)
	}
	topObj, _ := inner.AsObject()
	topObjWithID, _ := topObj.With("_id", String(NewID().String()))

	if _, err := FromObject(topObjWithID); err != nil {
		t.Fatalf("FromObject() on a within-limit document failed: %v", err)
	}
}

func TestDocument_Equal(t *testing.T) {
	id := NewID().String()
	a, _ := NewDocument(Field{"_id", String(id)}, Field{"n", Int64(1)})
	b, _ := NewDocument(Field{"_id", String(id)}, Field{"n", Int64(1)})
	c, _ := NewDocument(Field{"_id", String(id)}, Field{"n", Int64(2)})

	if !a.Equal(b) {
		t.Error("expected identical documents to be Equal")
	}
	if a.Equal(c) {
		t.Error("expected documents with different field values to not be Equal")
	}
}

func TestDocument_LargeDocument(t *testing.T) {
	const numFields = 10_000
	fields := make([]Field, 0, numFields+1)
	fields = append(fields, Field{"_id", String(NewID().String())})
	for i := 0; i < numFields; i++ {
		fields = append(fields, Field{fmt.Sprintf("field_%d", i), Int64(int64(i))})
	}

	d, err := NewDocument(fields...)
	if err != nil {
		t.Fatalf("NewDocument() with %d fields failed: %v", numFields, err)
	}

	v, ok := d.Get("field_9999")
	if !ok {
		t.Fatal("field_9999 not found in large document")
	}
	if got, _ := v.AsInt64(); got != 9999 {
		t.Errorf("field_9999 = %d, want 9999", got)
	}

	encoded, err := MarshalDocument(d)
	if err != nil {
		t.Fatalf("MarshalDocument() on large document failed: %v", err)
	}
	decoded, err := UnmarshalDocument(encoded)
	if err != nil {
		t.Fatalf("UnmarshalDocument() on large document failed: %v", err)
	}
	if !d.Equal(decoded) {
		t.Fatal("large document did not round-trip through Marshal/Unmarshal")
	}
}
