package document

import "testing"

func TestNewObject_RejectsDuplicateKey(t *testing.T) {
	_, err := NewObject(Field{"a", Int64(1)}, Field{"a", Int64(2)})
	if err == nil {
		t.Fatal("NewObject() succeeded with a duplicate key, want error")
	}
}

func TestValidateKey_RejectsInvalidKeys(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{"empty", ""},
		{"nul byte", "a\x00b"},
		{"contains dot", "profile.country"},
		{"leading dollar", "$set"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateKey(tc.key); err == nil {
				t.Errorf("ValidateKey(%q) succeeded, want error", tc.key)
			}
		})
	}
}

func TestValidateKey_AcceptsOrdinaryKeys(t *testing.T) {
	for _, key := range []string{"name", "_id", "age_2", "A-Z_09"} {
		if err := ValidateKey(key); err != nil {
			t.Errorf("ValidateKey(%q) = %v, want nil", key, err)
		}
	}
}

func TestObject_Get_PreservesOrderAndRetrieval(t *testing.T) {
	obj, err := NewObject(
		Field{"b", Int64(2)},
		Field{"a", Int64(1)},
	)
	if err != nil {
		t.Fatalf("NewObject() error: %v", err)
	}

	fields := obj.Fields()
	if len(fields) != 2 || fields[0].Key != "b" || fields[1].Key != "a" {
		t.Fatalf("Fields() = %+v, want original insertion order [b, a]", fields)
	}

	v, ok := obj.Get("a")
	if !ok {
		t.Fatal("Get(\"a\") not found")
	}
	if got, _ := v.AsInt64(); got != 1 {
		t.Errorf("Get(\"a\") = %d, want 1", got)
	}

	if _, ok := obj.Get("missing"); ok {
		t.Error("Get(\"missing\") found, want not found")
	}
}

func TestObject_With_ReplacesInPlaceAndAppends(t *testing.T) {
	obj, _ := NewObject(Field{"a", Int64(1)}, Field{"b", Int64(2)})

	replaced, err := obj.With("a", Int64(100))
	if err != nil {
		t.Fatalf("With() error: %v", err)
	}
	if v, _ := replaced.Get("a"); mustInt64(v) != 100 {
		t.Errorf("after With replace, a = %d, want 100", mustInt64(v))
	}
	// Order preserved: "a" stays first.
	if replaced.Fields()[0].Key != "a" {
		t.Errorf("With() replace should preserve original field position")
	}

	appended, err := obj.With("c", Int64(3))
	if err != nil {
		t.Fatalf("With() error: %v", err)
	}
	if appended.Len() != 3 {
		t.Fatalf("appended.Len() = %d, want 3", appended.Len())
	}

	// Original object must be unmutated (immutability).
	if obj.Len() != 2 {
		t.Errorf("original Object was mutated by With(): Len() = %d, want 2", obj.Len())
	}
	if v, _ := obj.Get("a"); mustInt64(v) != 1 {
		t.Errorf("original Object's field a was mutated: got %d, want 1", mustInt64(v))
	}
}

func TestObject_Without_RemovesField(t *testing.T) {
	obj, _ := NewObject(Field{"a", Int64(1)}, Field{"b", Int64(2)})
	result := obj.Without("a")

	if result.Has("a") {
		t.Error("Without(\"a\") still has field a")
	}
	if !result.Has("b") {
		t.Error("Without(\"a\") lost unrelated field b")
	}
	if !obj.Has("a") {
		t.Error("original Object was mutated by Without()")
	}
}

func TestObject_NilReceiver_BehavesAsEmpty(t *testing.T) {
	var obj *Object
	if obj.Len() != 0 {
		t.Errorf("nil Object.Len() = %d, want 0", obj.Len())
	}
	if obj.Has("x") {
		t.Error("nil Object.Has() = true, want false")
	}
	if _, ok := obj.Get("x"); ok {
		t.Error("nil Object.Get() ok = true, want false")
	}
}

func mustInt64(v Value) int64 {
	i, _ := v.AsInt64()
	return i
}
