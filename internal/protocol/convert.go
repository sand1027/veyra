// Package protocol holds the generated gRPC/protobuf code
// (veyrapb, generated from veyra.proto — never hand-edited) plus the
// conversion layer between the wire types and
// internal/engine/document / internal/engine/query, which is the
// actual non-generated logic this package owns.
package protocol

import (
	"fmt"
	"reflect"
	"sort"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
	"veyra/internal/protocol/veyrapb"
)

// SessionTokenMetadataKey is the gRPC metadata key both
// internal/server and sdk/go use to carry a session token on every
// authenticated RPC, per docs/API_AND_SDK_SPEC.md §3. Defined here
// (not duplicated as a literal in each) since both packages already
// depend on internal/protocol for the generated types.
const SessionTokenMetadataKey = "veyra-session-token"

// ValueToProto converts a document.Value to its wire representation.
func ValueToProto(v document.Value) *veyrapb.DocumentValue {
	switch v.Kind() {
	case document.KindNull:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_NullValue{NullValue: true}}
	case document.KindBool:
		b, _ := v.AsBool()
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_BoolValue{BoolValue: b}}
	case document.KindInt64:
		i, _ := v.AsInt64()
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_Int64Value{Int64Value: i}}
	case document.KindFloat64:
		f, _ := v.AsFloat64()
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_DoubleValue{DoubleValue: f}}
	case document.KindString:
		s, _ := v.AsString()
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_StringValue{StringValue: s}}
	case document.KindArray:
		arr, _ := v.AsArray()
		items := make([]*veyrapb.DocumentValue, len(arr))
		for i, elem := range arr {
			items[i] = ValueToProto(elem)
		}
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ArrayValue{ArrayValue: &veyrapb.DocumentArray{Items: items}}}
	case document.KindObject:
		obj, _ := v.AsObject()
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ObjectValue{ObjectValue: ObjectToProto(obj)}}
	default:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_NullValue{NullValue: true}}
	}
}

// ObjectToProto converts a *document.Object to its wire representation,
// preserving field order (a `repeated` field, not a protobuf map).
func ObjectToProto(obj *document.Object) *veyrapb.DocumentObject {
	fields := obj.Fields()
	out := make([]*veyrapb.DocumentField, len(fields))
	for i, f := range fields {
		out[i] = &veyrapb.DocumentField{Key: f.Key, Value: ValueToProto(f.Value)}
	}
	return &veyrapb.DocumentObject{Fields: out}
}

// DocumentToProto converts a document.Document.
func DocumentToProto(d document.Document) *veyrapb.DocumentObject {
	return ObjectToProto(d.Object())
}

// ValueFromProto converts a wire DocumentValue back to a document.Value.
func ValueFromProto(v *veyrapb.DocumentValue) (document.Value, error) {
	if v == nil {
		return document.Null(), nil
	}
	switch k := v.Kind.(type) {
	case *veyrapb.DocumentValue_NullValue, nil:
		return document.Null(), nil
	case *veyrapb.DocumentValue_BoolValue:
		return document.Bool(k.BoolValue), nil
	case *veyrapb.DocumentValue_Int64Value:
		return document.Int64(k.Int64Value), nil
	case *veyrapb.DocumentValue_DoubleValue:
		return document.Float64(k.DoubleValue), nil
	case *veyrapb.DocumentValue_StringValue:
		return document.String(k.StringValue), nil
	case *veyrapb.DocumentValue_ArrayValue:
		items := k.ArrayValue.GetItems()
		values := make([]document.Value, len(items))
		for i, item := range items {
			val, err := ValueFromProto(item)
			if err != nil {
				return document.Value{}, err
			}
			values[i] = val
		}
		return document.Array(values...), nil
	case *veyrapb.DocumentValue_ObjectValue:
		obj, err := ObjectFromProto(k.ObjectValue)
		if err != nil {
			return document.Value{}, err
		}
		return document.ObjectValue(obj), nil
	default:
		return document.Value{}, fmt.Errorf("protocol: unknown DocumentValue kind %T", k)
	}
}

// ObjectFromProto converts a wire DocumentObject back to a *document.Object.
func ObjectFromProto(o *veyrapb.DocumentObject) (*document.Object, error) {
	if o == nil {
		return document.NewObject()
	}
	fields := make([]document.Field, 0, len(o.GetFields()))
	for _, f := range o.GetFields() {
		val, err := ValueFromProto(f.GetValue())
		if err != nil {
			return nil, fmt.Errorf("protocol: field %q: %w", f.GetKey(), err)
		}
		fields = append(fields, document.Field{Key: f.GetKey(), Value: val})
	}
	return document.NewObject(fields...)
}

// DocumentFromProto converts a wire DocumentObject into a validated
// document.Document (requiring "_id", per engine/document's rules).
func DocumentFromProto(o *veyrapb.DocumentObject) (document.Document, error) {
	obj, err := ObjectFromProto(o)
	if err != nil {
		return document.Document{}, err
	}
	return document.FromObject(obj)
}

// FilterFromProto converts a wire filter DocumentObject into a
// query.M.
//
// This deliberately does NOT go through document.Object/ObjectFromProto:
// a filter legitimately uses "$"-prefixed keys as query operators
// (e.g. {"age": {"$gte": 18}}), which document.ValidateKey correctly
// rejects for *stored* documents (Milestone 2's rule reserving "$"
// for operators in data) but which a *filter* document is exactly
// made of. Conflating the two — found by a failing round-trip test,
// not reasoned out in advance — would silently turn any operator
// clause into an empty object. filterValueFromProto/filterObjectFromProto
// below convert directly to plain Go values instead, with no
// document-model validation in the way.
func FilterFromProto(o *veyrapb.DocumentObject) (query.M, error) {
	m, err := filterObjectFromProto(o)
	if err != nil {
		return nil, err
	}
	return query.M(m), nil
}

func filterValueFromProto(v *veyrapb.DocumentValue) (interface{}, error) {
	if v == nil {
		return nil, nil
	}
	switch k := v.Kind.(type) {
	case *veyrapb.DocumentValue_NullValue, nil:
		return nil, nil
	case *veyrapb.DocumentValue_BoolValue:
		return k.BoolValue, nil
	case *veyrapb.DocumentValue_Int64Value:
		return k.Int64Value, nil
	case *veyrapb.DocumentValue_DoubleValue:
		return k.DoubleValue, nil
	case *veyrapb.DocumentValue_StringValue:
		return k.StringValue, nil
	case *veyrapb.DocumentValue_ArrayValue:
		items := k.ArrayValue.GetItems()
		out := make([]interface{}, len(items))
		for i, item := range items {
			val, err := filterValueFromProto(item)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	case *veyrapb.DocumentValue_ObjectValue:
		return filterObjectFromProto(k.ObjectValue)
	default:
		return nil, fmt.Errorf("protocol: unknown DocumentValue kind %T", k)
	}
}

func filterObjectFromProto(o *veyrapb.DocumentObject) (map[string]interface{}, error) {
	out := make(map[string]interface{})
	if o == nil {
		return out, nil
	}
	for _, f := range o.GetFields() {
		val, err := filterValueFromProto(f.GetValue())
		if err != nil {
			return nil, fmt.Errorf("protocol: filter field %q: %w", f.GetKey(), err)
		}
		out[f.GetKey()] = val
	}
	return out, nil
}

// ValueToGo converts a wire DocumentValue directly to a plain Go value
// (map[string]interface{}, []interface{}, string, int64, float64,
// bool, nil), with none of document.Object's key validation — the
// same looseness filterValueFromProto needs for filters, and exactly
// what a client (sdk/go) wants when decoding a document it did not
// itself construct: the server already validated it, so re-validating
// client-side would only reject legitimate server state (e.g. if a
// future server-internal field ever used a reserved-looking key).
func ValueToGo(v *veyrapb.DocumentValue) (interface{}, error) {
	return filterValueFromProto(v)
}

// ObjectToGo is ValueToGo's DocumentObject-level counterpart.
func ObjectToGo(o *veyrapb.DocumentObject) (map[string]interface{}, error) {
	return filterObjectFromProto(o)
}

// GoToProto converts a plain Go value — the shape sdk/go's
// map[string]interface{} document/filter API uses — into its wire
// representation. Like ValueToGo, this is deliberately loose: it does
// not require "_id" and does not reject "$"-prefixed keys, so it
// works for both documents (validated server-side on arrival, via
// engine/collection's document.FromGoDocument) and filters (which
// legitimately use "$"-prefixed operator keys and are never run
// through document.Object at all).
func GoToProto(v interface{}) (*veyrapb.DocumentValue, error) {
	switch x := v.(type) {
	case nil:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_NullValue{NullValue: true}}, nil
	case bool:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_BoolValue{BoolValue: x}}, nil
	case int:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_Int64Value{Int64Value: int64(x)}}, nil
	case int32:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_Int64Value{Int64Value: int64(x)}}, nil
	case int64:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_Int64Value{Int64Value: x}}, nil
	case float32:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_DoubleValue{DoubleValue: float64(x)}}, nil
	case float64:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_DoubleValue{DoubleValue: x}}, nil
	case string:
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_StringValue{StringValue: x}}, nil
	case []interface{}:
		items := make([]*veyrapb.DocumentValue, len(x))
		for i, elem := range x {
			pv, err := GoToProto(elem)
			if err != nil {
				return nil, fmt.Errorf("protocol: index %d: %w", i, err)
			}
			items[i] = pv
		}
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ArrayValue{ArrayValue: &veyrapb.DocumentArray{Items: items}}}, nil
	case map[string]interface{}:
		obj, err := GoMapToObjectProto(x)
		if err != nil {
			return nil, err
		}
		return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ObjectValue{ObjectValue: obj}}, nil
	default:
		// Fall back to reflection for named types whose underlying
		// type is a string-keyed map or a slice — e.g. sdk/go's
		// veyra.M/veyra.Filter/veyra.Set (map[string]interface{} under
		// a distinct name). A plain type switch only matches the
		// exact type map[string]interface{}, not types merely
		// *defined as* that shape, so without this fallback every
		// nested veyra.M (as built by Gt/In/the aggregation examples
		// in docs/API_AND_SDK_SPEC.md §7) was silently rejected as
		// "unsupported Go type" — found via sdk/go's own integration
		// tests, not anticipated in advance.
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Map:
			if rv.Type().Key().Kind() != reflect.String {
				return nil, fmt.Errorf("protocol: unsupported Go type %T (map key must be string)", v)
			}
			m := make(map[string]interface{}, rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				m[iter.Key().String()] = iter.Value().Interface()
			}
			obj, err := GoMapToObjectProto(m)
			if err != nil {
				return nil, err
			}
			return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ObjectValue{ObjectValue: obj}}, nil
		case reflect.Slice, reflect.Array:
			items := make([]*veyrapb.DocumentValue, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				pv, err := GoToProto(rv.Index(i).Interface())
				if err != nil {
					return nil, fmt.Errorf("protocol: index %d: %w", i, err)
				}
				items[i] = pv
			}
			return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ArrayValue{ArrayValue: &veyrapb.DocumentArray{Items: items}}}, nil
		default:
			return nil, fmt.Errorf("protocol: unsupported Go type %T", v)
		}
	}
}

// GoMapToObjectProto converts a map[string]interface{} into a wire
// DocumentObject. Fields are emitted in sorted-key order for
// determinism, since a Go map has no defined iteration order — the
// same convention document.FromGo uses.
func GoMapToObjectProto(m map[string]interface{}) (*veyrapb.DocumentObject, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fields := make([]*veyrapb.DocumentField, 0, len(keys))
	for _, k := range keys {
		pv, err := GoToProto(m[k])
		if err != nil {
			return nil, fmt.Errorf("protocol: field %q: %w", k, err)
		}
		fields = append(fields, &veyrapb.DocumentField{Key: k, Value: pv})
	}
	return &veyrapb.DocumentObject{Fields: fields}, nil
}

// QuerySpecFromProto converts a wire QuerySpec into a query.Query.
func QuerySpecFromProto(q *veyrapb.QuerySpec) (query.Query, error) {
	if q == nil {
		return query.Query{}, nil
	}
	filter, err := FilterFromProto(q.GetFilter())
	if err != nil {
		return query.Query{}, err
	}
	result := query.Query{Filter: filter, ResumeAfterID: q.GetResumeAfterId()}
	for _, s := range q.GetSort() {
		result.Sort = append(result.Sort, query.SortKey{Field: s.GetField(), Descending: s.GetDescending()})
	}
	if q.Limit != nil {
		limit := int(q.GetLimit())
		result.Limit = &limit
	}
	if q.Skip != nil {
		skip := int(q.GetSkip())
		result.Skip = &skip
	}
	if proj := q.GetProjection(); proj != nil {
		result.Projection = &query.Projection{Include: proj.GetInclude(), Fields: proj.GetFields()}
	}
	return result, nil
}
