package collection

import (
	"testing"

	"veyra/internal/engine/document"
)

func TestMatches_EmptyFilterMatchesAll(t *testing.T) {
	d, _ := document.NewDocument(document.Field{Key: "_id", Value: document.String("1")})
	ok, err := Matches(d, nil)
	if err != nil || !ok {
		t.Fatalf("Matches(nil) = %v, %v; want true, nil", ok, err)
	}
}

func TestMatches_MissingFieldDoesNotMatch(t *testing.T) {
	d, _ := document.NewDocument(document.Field{Key: "_id", Value: document.String("1")})
	ok, err := Matches(d, Filter{"missing": "x"})
	if err != nil {
		t.Fatalf("Matches() error: %v", err)
	}
	if ok {
		t.Error("Matches() = true for a filter on a missing field, want false")
	}
}

func TestApply_SetAndUnsetTogether(t *testing.T) {
	d, _ := document.NewDocument(
		document.Field{Key: "_id", Value: document.String("1")},
		document.Field{Key: "a", Value: document.Int64(1)},
		document.Field{Key: "b", Value: document.Int64(2)},
	)
	updated, err := Apply(d, Update{
		Set:   map[string]interface{}{"c": int64(3)},
		Unset: []string{"a"},
	})
	if err != nil {
		t.Fatalf("Apply() error: %v", err)
	}
	if _, ok := updated.Get("a"); ok {
		t.Error("expected 'a' to be unset")
	}
	if v, ok := updated.Get("b"); !ok || mustInt(v) != 2 {
		t.Error("expected 'b' to be unchanged")
	}
	if v, ok := updated.Get("c"); !ok || mustInt(v) != 3 {
		t.Error("expected 'c' to be set")
	}
}

func TestApply_RejectsIDUnset(t *testing.T) {
	d, _ := document.NewDocument(document.Field{Key: "_id", Value: document.String("1")})
	if _, err := Apply(d, Update{Unset: []string{"_id"}}); err == nil {
		t.Fatal("Apply() succeeded unsetting _id, want error")
	}
}

func TestUpdate_IsEmpty(t *testing.T) {
	if !(Update{}).IsEmpty() {
		t.Error("zero-value Update.IsEmpty() = false, want true")
	}
	if (Update{Set: map[string]interface{}{"a": 1}}).IsEmpty() {
		t.Error("Update with a Set entry IsEmpty() = true, want false")
	}
}

func mustInt(v document.Value) int64 {
	i, _ := v.AsInt64()
	return i
}
