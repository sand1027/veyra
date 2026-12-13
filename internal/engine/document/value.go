// Package document implements Veyra's internal document representation:
// a dynamically typed, JSON-like value tree (null, bool, int64, float64,
// string, array, object), a unique document identifier type, a versioned
// binary serialization format, and conversions to/from plain Go values
// for the parts of the system (API layer, tests, SDK) that work with
// map[string]interface{}-shaped documents. See docs/PRODUCT_SPEC.md §4.1
// and docs/STORAGE_ENGINE_DESIGN.md (document model, format versioning).
package document

import (
	"fmt"
	"math"
)

// Kind identifies which of Veyra's supported value types a Value holds.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindInt64
	KindFloat64
	KindString
	KindArray
	KindObject
)

func (k Kind) String() string {
	switch k {
	case KindNull:
		return "null"
	case KindBool:
		return "bool"
	case KindInt64:
		return "int64"
	case KindFloat64:
		return "float64"
	case KindString:
		return "string"
	case KindArray:
		return "array"
	case KindObject:
		return "object"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(k))
	}
}

// Value is an immutable node in a document's value tree. The zero Value
// is KindNull. Values are safe to share and copy (copying a Value never
// mutates shared state; Array/Object construction always produces a new
// backing structure, see object.go).
type Value struct {
	kind Kind
	b    bool
	i    int64
	f    float64
	s    string
	arr  []Value
	obj  *Object
}

// Null returns the null value.
func Null() Value { return Value{kind: KindNull} }

// Bool returns a boolean value.
func Bool(b bool) Value { return Value{kind: KindBool, b: b} }

// Int64 returns an integer value.
func Int64(i int64) Value { return Value{kind: KindInt64, i: i} }

// Float64 returns a floating-point value. NaN and Inf are rejected by
// Validate (see document.go) but can be constructed here; callers that
// accept external input should validate before persisting.
func Float64(f float64) Value { return Value{kind: KindFloat64, f: f} }

// String returns a string value.
func String(s string) Value { return Value{kind: KindString, s: s} }

// Array returns an array value. The input slice is copied so later
// mutation of the caller's slice cannot affect the returned Value.
func Array(items ...Value) Value {
	cp := make([]Value, len(items))
	copy(cp, items)
	return Value{kind: KindArray, arr: cp}
}

// Object returns an object value built from fields, or an error if
// fields contains a duplicate or invalid key (see object.go).
func ObjectValue(obj *Object) Value {
	return Value{kind: KindObject, obj: obj}
}

// Kind reports which type of value this is.
func (v Value) Kind() Kind { return v.kind }

// IsNull reports whether v is the null value.
func (v Value) IsNull() bool { return v.kind == KindNull }

// AsBool returns v's boolean value and true if v is KindBool, or
// (false, false) otherwise. Every accessor follows this (value, ok)
// pattern rather than panicking on a type mismatch, since Values
// routinely come from untrusted external input (API requests, stored
// data being read back).
func (v Value) AsBool() (bool, bool) {
	if v.kind != KindBool {
		return false, false
	}
	return v.b, true
}

// AsInt64 returns v's integer value and true if v is KindInt64.
func (v Value) AsInt64() (int64, bool) {
	if v.kind != KindInt64 {
		return 0, false
	}
	return v.i, true
}

// AsFloat64 returns v's float value and true if v is KindFloat64.
func (v Value) AsFloat64() (float64, bool) {
	if v.kind != KindFloat64 {
		return 0, false
	}
	return v.f, true
}

// AsNumber returns v's numeric value as a float64 and true if v is
// KindInt64 or KindFloat64, widening int64 to float64 — a convenience
// for callers (e.g. the future query/aggregation engines) that want to
// compare or accumulate across both numeric kinds without special-casing
// each call site.
func (v Value) AsNumber() (float64, bool) {
	switch v.kind {
	case KindInt64:
		return float64(v.i), true
	case KindFloat64:
		return v.f, true
	default:
		return 0, false
	}
}

// AsString returns v's string value and true if v is KindString.
func (v Value) AsString() (string, bool) {
	if v.kind != KindString {
		return "", false
	}
	return v.s, true
}

// AsArray returns v's elements and true if v is KindArray. The returned
// slice must not be mutated by the caller; it may share backing storage
// with the Value.
func (v Value) AsArray() ([]Value, bool) {
	if v.kind != KindArray {
		return nil, false
	}
	return v.arr, true
}

// AsObject returns v's Object and true if v is KindObject.
func (v Value) AsObject() (*Object, bool) {
	if v.kind != KindObject {
		return nil, false
	}
	return v.obj, true
}

// Equal reports whether v and other represent the same value: equal
// kind and equal content, recursively for arrays/objects. Object field
// order matters (two objects with the same fields in different orders
// are not Equal) because field order is part of a document's
// serialized identity (docs/STORAGE_ENGINE_DESIGN.md requires
// deterministic encoding).
func (v Value) Equal(other Value) bool {
	if v.kind != other.kind {
		return false
	}
	switch v.kind {
	case KindNull:
		return true
	case KindBool:
		return v.b == other.b
	case KindInt64:
		return v.i == other.i
	case KindFloat64:
		return v.f == other.f || (math.IsNaN(v.f) && math.IsNaN(other.f))
	case KindString:
		return v.s == other.s
	case KindArray:
		if len(v.arr) != len(other.arr) {
			return false
		}
		for i := range v.arr {
			if !v.arr[i].Equal(other.arr[i]) {
				return false
			}
		}
		return true
	case KindObject:
		return v.obj.Equal(other.obj)
	default:
		return false
	}
}
