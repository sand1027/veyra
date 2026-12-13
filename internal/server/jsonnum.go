package server

import "encoding/json"

// normalizeNumbers recursively converts every json.Number produced by
// a json.Decoder.UseNumber() decode (see decodeJSONBody) into a
// native int64 (if it parses as a whole number) or float64 otherwise
// — so every downstream engine package (query, aggregation, document)
// only ever sees exactly the same {int64, float64, string, bool,
// map[string]interface{}, []interface{}, nil} shape the gRPC data
// plane's own loose conversion already produces
// (objectFromProtoLoose). This keeps every engine package itself
// unaware that json.Number exists, rather than teaching aggregation's
// and query's many small numeric-handling helpers (e.g.
// aggregation.asInt, which only ever checked int/int64/float64) a
// second numeric representation each — found necessary when
// TestAdminAPI_Aggregate's $sort stage ({"_id": 1}) failed with
// "direction must be 1 or -1" because asInt didn't recognize the
// json.Number(1) UseNumber decoding had produced.
func normalizeNumbers(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, val := range x {
			out[k] = normalizeNumbers(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, val := range x {
			out[i] = normalizeNumbers(val)
		}
		return out
	default:
		return v
	}
}

// normalizeMap is normalizeNumbers specialized for the
// map[string]interface{} shape every document/filter/stage body in
// this package uses; nil in, nil out.
func normalizeMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return nil
	}
	out, _ := normalizeNumbers(m).(map[string]interface{})
	return out
}
