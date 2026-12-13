package document

import "testing"

func TestValue_Accessors_RoundTrip(t *testing.T) {
	cases := []struct {
		name string
		v    Value
		kind Kind
	}{
		{"null", Null(), KindNull},
		{"bool", Bool(true), KindBool},
		{"int64", Int64(42), KindInt64},
		{"float64", Float64(3.14), KindFloat64},
		{"string", String("hello"), KindString},
		{"array", Array(Int64(1), Int64(2)), KindArray},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.v.Kind() != tc.kind {
				t.Fatalf("Kind() = %v, want %v", tc.v.Kind(), tc.kind)
			}
		})
	}
}

func TestValue_Accessors_WrongKindReturnsNotOK(t *testing.T) {
	v := String("x")

	if _, ok := v.AsBool(); ok {
		t.Error("AsBool() ok = true for a string value, want false")
	}
	if _, ok := v.AsInt64(); ok {
		t.Error("AsInt64() ok = true for a string value, want false")
	}
	if _, ok := v.AsFloat64(); ok {
		t.Error("AsFloat64() ok = true for a string value, want false")
	}
	if _, ok := v.AsArray(); ok {
		t.Error("AsArray() ok = true for a string value, want false")
	}
	if _, ok := v.AsObject(); ok {
		t.Error("AsObject() ok = true for a string value, want false")
	}
}

func TestValue_AsNumber_WidensInt64AndFloat64(t *testing.T) {
	f, ok := Int64(7).AsNumber()
	if !ok || f != 7 {
		t.Errorf("AsNumber() on Int64(7) = (%v, %v), want (7, true)", f, ok)
	}
	f, ok = Float64(2.5).AsNumber()
	if !ok || f != 2.5 {
		t.Errorf("AsNumber() on Float64(2.5) = (%v, %v), want (2.5, true)", f, ok)
	}
	if _, ok := String("x").AsNumber(); ok {
		t.Error("AsNumber() on a string should not be ok")
	}
}

func TestValue_Equal(t *testing.T) {
	a, _ := NewObject(Field{"x", Int64(1)}, Field{"y", String("a")})
	b, _ := NewObject(Field{"x", Int64(1)}, Field{"y", String("a")})
	c, _ := NewObject(Field{"y", String("a")}, Field{"x", Int64(1)}) // different order

	if !ObjectValue(a).Equal(ObjectValue(b)) {
		t.Error("expected equal objects with same field order to be Equal")
	}
	if ObjectValue(a).Equal(ObjectValue(c)) {
		t.Error("expected objects with different field order to not be Equal")
	}
	if Array(Int64(1), Int64(2)).Equal(Array(Int64(1), Int64(3))) {
		t.Error("expected different arrays to not be Equal")
	}
	if !Null().Equal(Null()) {
		t.Error("expected Null() to Equal Null()")
	}
}

func TestValue_Array_CopiesInput(t *testing.T) {
	items := []Value{Int64(1), Int64(2)}
	v := Array(items...)
	items[0] = Int64(999) // mutate caller's slice after construction

	arr, _ := v.AsArray()
	if got, _ := arr[0].AsInt64(); got != 1 {
		t.Errorf("Array() value was affected by post-construction mutation of input slice: got %d, want 1", got)
	}
}
