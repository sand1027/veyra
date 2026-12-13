package document

import (
	"reflect"
	"testing"
)

func TestFromGo_ToGo_RoundTrip(t *testing.T) {
	in := map[string]interface{}{
		"name": "Alex",
		"age":  int64(24),
		"active": true,
		"score":  3.5,
		"tags":   []interface{}{"vip", "beta"},
		"nested": map[string]interface{}{"city": "NYC"},
		"nothing": nil,
	}

	v, err := FromGo(in)
	if err != nil {
		t.Fatalf("FromGo() error: %v", err)
	}
	obj, ok := v.AsObject()
	if !ok {
		t.Fatal("FromGo() on a map did not produce an object Value")
	}

	name, _ := obj.Get("name")
	if s, _ := name.AsString(); s != "Alex" {
		t.Errorf("name = %q, want Alex", s)
	}
	age, _ := obj.Get("age")
	if n, _ := age.AsInt64(); n != 24 {
		t.Errorf("age = %d, want 24", n)
	}

	out := ToGo(v)
	outMap, ok := out.(map[string]interface{})
	if !ok {
		t.Fatalf("ToGo() = %T, want map[string]interface{}", out)
	}
	if !reflect.DeepEqual(outMap["tags"], []interface{}{"vip", "beta"}) {
		t.Errorf("tags = %v, want [vip beta]", outMap["tags"])
	}
	if outMap["nothing"] != nil {
		t.Errorf("nothing = %v, want nil", outMap["nothing"])
	}
}

func TestFromGo_RejectsUnsupportedType(t *testing.T) {
	type weird struct{ X int }
	if _, err := FromGo(weird{X: 1}); err == nil {
		t.Fatal("FromGo() succeeded on an unsupported Go type, want error")
	}
}

func TestFromGoDocument_UsesProvidedID(t *testing.T) {
	id := NewID().String()
	d, err := FromGoDocument(map[string]interface{}{
		"_id":  id,
		"name": "Alex",
	})
	if err != nil {
		t.Fatalf("FromGoDocument() error: %v", err)
	}
	if d.ID() != id {
		t.Errorf("ID() = %q, want %q", d.ID(), id)
	}
}

func TestFromGoDocument_RequiresID(t *testing.T) {
	_, err := FromGoDocument(map[string]interface{}{"name": "Alex"})
	if err == nil {
		t.Fatal("FromGoDocument() succeeded without _id, want error")
	}
}

func TestToGoDocument(t *testing.T) {
	id := NewID().String()
	d, _ := NewDocument(Field{"_id", String(id)}, Field{"name", String("Alex")})
	out := ToGoDocument(d)
	if out["_id"] != id {
		t.Errorf("_id = %v, want %v", out["_id"], id)
	}
	if out["name"] != "Alex" {
		t.Errorf("name = %v, want Alex", out["name"])
	}
}

func TestFromGo_SortsMapKeysDeterministically(t *testing.T) {
	m := map[string]interface{}{"z": 1, "a": 2, "m": 3}
	v1, _ := FromGo(m)
	v2, _ := FromGo(m)

	enc1, _ := Marshal(v1)
	enc2, _ := Marshal(v2)
	if string(enc1) != string(enc2) {
		t.Error("FromGo() on the same map produced different byte encodings across calls")
	}

	obj, _ := v1.AsObject()
	fields := obj.Fields()
	for i := 1; i < len(fields); i++ {
		if fields[i-1].Key > fields[i].Key {
			t.Fatalf("fields not sorted: %q appears before %q", fields[i-1].Key, fields[i].Key)
		}
	}
}
