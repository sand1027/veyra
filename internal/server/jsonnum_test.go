package server

import (
	"bytes"
	"encoding/json"
	"testing"
)

func decodeUseNumber(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var m map[string]interface{}
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode() error: %v", err)
	}
	return m
}

func TestNormalizeNumbers_WholeNumberBecomesInt64(t *testing.T) {
	m := decodeUseNumber(t, `{"age": 30}`)
	got := normalizeMap(m)
	if v, ok := got["age"].(int64); !ok || v != 30 {
		t.Errorf("age = %v (%T), want int64(30)", got["age"], got["age"])
	}
}

func TestNormalizeNumbers_DecimalBecomesFloat64(t *testing.T) {
	m := decodeUseNumber(t, `{"price": 19.99}`)
	got := normalizeMap(m)
	if v, ok := got["price"].(float64); !ok || v != 19.99 {
		t.Errorf("price = %v (%T), want float64(19.99)", got["price"], got["price"])
	}
}

func TestNormalizeNumbers_RecursesThroughNestedMapsAndArrays(t *testing.T) {
	m := decodeUseNumber(t, `{"filter": {"age": {"$gt": 18}}, "tags": [1, 2, 3]}`)
	got := normalizeMap(m)

	filter := got["filter"].(map[string]interface{})
	ageClause := filter["age"].(map[string]interface{})
	if v, ok := ageClause["$gt"].(int64); !ok || v != 18 {
		t.Errorf("$gt = %v (%T), want int64(18)", ageClause["$gt"], ageClause["$gt"])
	}

	tags := got["tags"].([]interface{})
	for i, want := range []int64{1, 2, 3} {
		if v, ok := tags[i].(int64); !ok || v != want {
			t.Errorf("tags[%d] = %v (%T), want int64(%d)", i, tags[i], tags[i], want)
		}
	}
}

func TestNormalizeNumbers_LeavesNonNumbersUntouched(t *testing.T) {
	m := decodeUseNumber(t, `{"name": "Alex", "active": true, "note": null}`)
	got := normalizeMap(m)
	if got["name"] != "Alex" {
		t.Errorf("name = %v, want Alex", got["name"])
	}
	if got["active"] != true {
		t.Errorf("active = %v, want true", got["active"])
	}
	if got["note"] != nil {
		t.Errorf("note = %v, want nil", got["note"])
	}
}

func TestNormalizeMap_NilInNilOut(t *testing.T) {
	if got := normalizeMap(nil); got != nil {
		t.Errorf("normalizeMap(nil) = %v, want nil", got)
	}
}
