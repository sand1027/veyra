package document

import (
	"encoding/json"
	"fmt"
	"sort"
)

// FromGo converts a plain Go value — the shape produced by
// encoding/json.Unmarshal into interface{}, and the shape the Go SDK's
// map[string]interface{} document API uses
// (docs/API_AND_SDK_SPEC.md §7) — into a Value tree. Supported inputs:
// nil, bool, string, int/int32/int64, float32/float64, json.Number,
// []interface{}, map[string]interface{}, and anything already a Value
// (returned as-is).
//
// map[string]interface{} has no defined iteration order, so fields are
// emitted in sorted key order for determinism (two calls with the same
// map produce byte-identical output) rather than Go's randomized map
// iteration order — callers that need to preserve a specific field
// order should build the Object directly via NewObject instead of
// going through FromGo.
func FromGo(in interface{}) (Value, error) {
	switch x := in.(type) {
	case nil:
		return Null(), nil
	case Value:
		return x, nil
	case bool:
		return Bool(x), nil
	case string:
		return String(x), nil
	case int:
		return Int64(int64(x)), nil
	case int32:
		return Int64(int64(x)), nil
	case int64:
		return Int64(x), nil
	case float32:
		return Float64(float64(x)), nil
	case float64:
		return Float64(x), nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return Int64(i), nil
		}
		f, err := x.Float64()
		if err != nil {
			return Value{}, fmt.Errorf("document: invalid json.Number %q: %w", x, err)
		}
		return Float64(f), nil
	case []interface{}:
		items := make([]Value, len(x))
		for i, elem := range x {
			v, err := FromGo(elem)
			if err != nil {
				return Value{}, fmt.Errorf("document: array index %d: %w", i, err)
			}
			items[i] = v
		}
		return Array(items...), nil
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fields := make([]Field, 0, len(keys))
		for _, k := range keys {
			v, err := FromGo(x[k])
			if err != nil {
				return Value{}, fmt.Errorf("document: field %q: %w", k, err)
			}
			fields = append(fields, Field{Key: k, Value: v})
		}
		obj, err := NewObject(fields...)
		if err != nil {
			return Value{}, err
		}
		return ObjectValue(obj), nil
	default:
		return Value{}, fmt.Errorf("document: unsupported Go type %T", in)
	}
}

// FromGoDocument converts a map[string]interface{} into a validated
// Document (requiring "_id" to already be present as a string; callers
// that want auto-generated IDs assign one before calling this, which
// Milestone 4's Insert path does).
func FromGoDocument(in map[string]interface{}) (Document, error) {
	v, err := FromGo(in)
	if err != nil {
		return Document{}, err
	}
	obj, _ := v.AsObject()
	return FromObject(obj)
}

// ToGo converts a Value tree back into plain Go values
// (map[string]interface{}, []interface{}, string, int64, float64,
// bool, nil), the inverse of FromGo. Round-tripping a value through
// FromGo then ToGo is lossless for everything except map key order
// (see FromGo's doc comment).
func ToGo(v Value) interface{} {
	switch v.kind {
	case KindNull:
		return nil
	case KindBool:
		return v.b
	case KindInt64:
		return v.i
	case KindFloat64:
		return v.f
	case KindString:
		return v.s
	case KindArray:
		out := make([]interface{}, len(v.arr))
		for i, elem := range v.arr {
			out[i] = ToGo(elem)
		}
		return out
	case KindObject:
		out := make(map[string]interface{}, v.obj.Len())
		for _, f := range v.obj.Fields() {
			out[f.Key] = ToGo(f.Value)
		}
		return out
	default:
		return nil
	}
}

// ToGoDocument converts a Document to a map[string]interface{}.
func ToGoDocument(d Document) map[string]interface{} {
	return ToGo(d.Value()).(map[string]interface{})
}
