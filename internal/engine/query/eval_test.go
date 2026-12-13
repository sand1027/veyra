package query

import (
	"testing"

	"veyra/internal/engine/document"
)

func mustDoc(t *testing.T, fields map[string]interface{}) document.Document {
	t.Helper()
	if _, ok := fields["_id"]; !ok {
		fields["_id"] = document.NewID().String()
	}
	d, err := document.FromGoDocument(fields)
	if err != nil {
		t.Fatalf("building test document: %v", err)
	}
	return d
}

func evalFilter(t *testing.T, doc document.Document, filter M) bool {
	t.Helper()
	expr, err := Parse(filter)
	if err != nil {
		t.Fatalf("Parse(%v) error: %v", filter, err)
	}
	ok, err := Evaluate(doc, expr)
	if err != nil {
		t.Fatalf("Evaluate() error: %v", err)
	}
	return ok
}

// Each case below states the expected result as independently reasoned
// fact about the operator's documented semantics, not derived from the
// implementation — this is the "correctness against independently
// calculated expected results" the project's testing strategy calls for.
func TestEvaluate_ComparisonOperators(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{"age": int64(30), "name": "Alex"})

	cases := []struct {
		name   string
		filter M
		want   bool
	}{
		{"eq match", M{"age": int64(30)}, true},
		{"eq mismatch", M{"age": int64(31)}, false},
		{"explicit $eq", M{"age": M{"$eq": int64(30)}}, true},
		{"$ne match (different value)", M{"age": M{"$ne": int64(31)}}, true},
		{"$ne mismatch (same value)", M{"age": M{"$ne": int64(30)}}, false},
		{"$gt true", M{"age": M{"$gt": int64(29)}}, true},
		{"$gt false (equal)", M{"age": M{"$gt": int64(30)}}, false},
		{"$gte true (equal)", M{"age": M{"$gte": int64(30)}}, true},
		{"$gte false", M{"age": M{"$gte": int64(31)}}, false},
		{"$lt true", M{"age": M{"$lt": int64(31)}}, true},
		{"$lt false (equal)", M{"age": M{"$lt": int64(30)}}, false},
		{"$lte true (equal)", M{"age": M{"$lte": int64(30)}}, true},
		{"$lte false", M{"age": M{"$lte": int64(29)}}, false},
		{"string eq", M{"name": "Alex"}, true},
		{"string eq mismatch", M{"name": "Sam"}, false},
		{"missing field never matches comparison", M{"missing": int64(1)}, false},
		{"missing field $ne is true (absence isn't equality)", M{"missing": M{"$ne": int64(1)}}, true},
		{"incomparable types for $gt is false, not an error", M{"name": M{"$gt": int64(5)}}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalFilter(t, doc, tc.filter); got != tc.want {
				t.Errorf("filter %v on %v = %v, want %v", tc.filter, document.ToGoDocument(doc), got, tc.want)
			}
		})
	}
}

func TestEvaluate_InNin(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{"status": "active"})

	cases := []struct {
		name   string
		filter M
		want   bool
	}{
		{"$in match", M{"status": M{"$in": []interface{}{"active", "pending"}}}, true},
		{"$in no match", M{"status": M{"$in": []interface{}{"pending", "done"}}}, false},
		{"$nin match (not in list)", M{"status": M{"$nin": []interface{}{"pending", "done"}}}, true},
		{"$nin no match (is in list)", M{"status": M{"$nin": []interface{}{"active", "pending"}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalFilter(t, doc, tc.filter); got != tc.want {
				t.Errorf("filter %v = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluate_LogicalOperators(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{"age": int64(30), "status": "active"})

	cases := []struct {
		name   string
		filter M
		want   bool
	}{
		{
			"$and both true",
			M{"$and": []interface{}{M{"age": int64(30)}, M{"status": "active"}}},
			true,
		},
		{
			"$and one false",
			M{"$and": []interface{}{M{"age": int64(30)}, M{"status": "inactive"}}},
			false,
		},
		{
			"implicit AND via multiple top-level keys",
			M{"age": int64(30), "status": "active"},
			true,
		},
		{
			"implicit AND, one mismatched",
			M{"age": int64(30), "status": "inactive"},
			false,
		},
		{
			"$or one true",
			M{"$or": []interface{}{M{"age": int64(99)}, M{"status": "active"}}},
			true,
		},
		{
			"$or both false",
			M{"$or": []interface{}{M{"age": int64(99)}, M{"status": "inactive"}}},
			false,
		},
		{
			"$not negates a true inner filter",
			M{"$not": M{"status": "active"}},
			false,
		},
		{
			"$not negates a false inner filter",
			M{"$not": M{"status": "inactive"}},
			true,
		},
		{
			"nested $and/$or",
			M{"$and": []interface{}{
				M{"age": int64(30)},
				M{"$or": []interface{}{M{"status": "inactive"}, M{"status": "active"}}},
			}},
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalFilter(t, doc, tc.filter); got != tc.want {
				t.Errorf("filter %v = %v, want %v", tc.filter, got, tc.want)
			}
		})
	}
}

func TestEvaluate_NestedFieldAccess(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{
		"profile": map[string]interface{}{"country": "US", "age": int64(22)},
	})

	if !evalFilter(t, doc, M{"profile.country": "US"}) {
		t.Error("expected profile.country == US to match")
	}
	if evalFilter(t, doc, M{"profile.country": "FR"}) {
		t.Error("expected profile.country == FR to not match")
	}
	if !evalFilter(t, doc, M{"profile.age": M{"$gte": int64(18)}}) {
		t.Error("expected nested numeric comparison to match")
	}
	if evalFilter(t, doc, M{"profile.missing": "x"}) {
		t.Error("expected a missing nested field to not match")
	}
}

func TestEvaluate_ArrayMatching(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{
		"tags": []interface{}{"vip", "beta"},
	})

	if !evalFilter(t, doc, M{"tags": "vip"}) {
		t.Error("expected {tags: vip} to match an array containing vip (element-match semantics)")
	}
	if evalFilter(t, doc, M{"tags": "gold"}) {
		t.Error("expected {tags: gold} to not match when gold is absent from the array")
	}
	if !evalFilter(t, doc, M{"tags": M{"$in": []interface{}{"gold", "beta"}}}) {
		t.Error("expected $in to match via array element intersection")
	}
}

func TestParse_RejectsInvalidFilters(t *testing.T) {
	cases := []struct {
		name   string
		filter M
	}{
		{"unknown top-level operator", M{"$foo": M{}}},
		{"unknown field operator", M{"age": M{"$foo": 1}}},
		{"empty $and array", M{"$and": []interface{}{}}},
		{"empty $or array", M{"$or": []interface{}{}}},
		{"$in with non-array", M{"age": M{"$in": "not-an-array"}}},
		{"mixed operator and plain keys", M{"age": M{"$gt": 1, "plain": 2}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.filter); err == nil {
				t.Errorf("Parse(%v) succeeded, want error", tc.filter)
			}
		})
	}
}

func TestParse_EmptyFilterMatchesEverything(t *testing.T) {
	doc := mustDoc(t, map[string]interface{}{"x": int64(1)})
	if !evalFilter(t, doc, nil) {
		t.Error("expected a nil filter to match")
	}
	if !evalFilter(t, doc, M{}) {
		t.Error("expected an empty filter to match")
	}
}
