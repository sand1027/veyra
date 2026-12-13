package protocol

import (
	"testing"

	"veyra/internal/engine/document"
	"veyra/internal/protocol/veyrapb"
)

func TestDocument_RoundTripsThroughProto(t *testing.T) {
	profile, _ := document.NewObject(document.Field{Key: "country", Value: document.String("US")})
	d, err := document.NewDocument(
		document.Field{Key: "_id", Value: document.String("1")},
		document.Field{Key: "name", Value: document.String("Alex")},
		document.Field{Key: "age", Value: document.Int64(30)},
		document.Field{Key: "score", Value: document.Float64(3.5)},
		document.Field{Key: "active", Value: document.Bool(true)},
		document.Field{Key: "nothing", Value: document.Null()},
		document.Field{Key: "tags", Value: document.Array(document.String("a"), document.String("b"))},
		document.Field{Key: "profile", Value: document.ObjectValue(profile)},
	)
	if err != nil {
		t.Fatalf("building fixture: %v", err)
	}

	wire := DocumentToProto(d)
	back, err := DocumentFromProto(wire)
	if err != nil {
		t.Fatalf("DocumentFromProto() error: %v", err)
	}
	if !d.Equal(back) {
		t.Fatalf("document did not round-trip:\noriginal: %+v\nback:     %+v", document.ToGoDocument(d), document.ToGoDocument(back))
	}
}

func TestValue_DistinguishesInt64FromFloat64AcrossProto(t *testing.T) {
	intVal := document.Int64(5)
	floatVal := document.Float64(5.0)

	backInt, err := ValueFromProto(ValueToProto(intVal))
	if err != nil {
		t.Fatalf("ValueFromProto() error: %v", err)
	}
	if backInt.Kind() != document.KindInt64 {
		t.Errorf("int64 value became kind %v after round-trip, want KindInt64", backInt.Kind())
	}

	backFloat, err := ValueFromProto(ValueToProto(floatVal))
	if err != nil {
		t.Fatalf("ValueFromProto() error: %v", err)
	}
	if backFloat.Kind() != document.KindFloat64 {
		t.Errorf("float64 value became kind %v after round-trip, want KindFloat64", backFloat.Kind())
	}
}

func TestObject_PreservesFieldOrderAcrossProto(t *testing.T) {
	obj, _ := document.NewObject(
		document.Field{Key: "z", Value: document.Int64(1)},
		document.Field{Key: "a", Value: document.Int64(2)},
		document.Field{Key: "m", Value: document.Int64(3)},
	)
	wire := ObjectToProto(obj)
	back, err := ObjectFromProto(wire)
	if err != nil {
		t.Fatalf("ObjectFromProto() error: %v", err)
	}
	fields := back.Fields()
	if len(fields) != 3 || fields[0].Key != "z" || fields[1].Key != "a" || fields[2].Key != "m" {
		t.Fatalf("field order not preserved: %+v", fields)
	}
}

func TestFilterFromProto_ConvertsNestedOperators(t *testing.T) {
	// Built directly as wire messages, not via document.NewObject:
	// "$gte" is a valid filter-operator key but not a valid *document*
	// field key (document.ValidateKey rejects "$"-prefixed keys for
	// stored data) — see FilterFromProto's doc comment for why filters
	// take a separate conversion path.
	wire := &veyrapb.DocumentObject{
		Fields: []*veyrapb.DocumentField{
			{Key: "status", Value: ValueToProto(document.String("active"))},
			{Key: "age", Value: &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ObjectValue{
				ObjectValue: &veyrapb.DocumentObject{
					Fields: []*veyrapb.DocumentField{
						{Key: "$gte", Value: ValueToProto(document.Int64(18))},
					},
				},
			}}},
		},
	}

	m, err := FilterFromProto(wire)
	if err != nil {
		t.Fatalf("FilterFromProto() error: %v", err)
	}
	if m["status"] != "active" {
		t.Errorf("status = %v, want active", m["status"])
	}
	ageMap, ok := m["age"].(map[string]interface{})
	if !ok {
		t.Fatalf("age = %T, want map[string]interface{}", m["age"])
	}
	if ageMap["$gte"] != int64(18) {
		t.Errorf("age.$gte = %v, want 18", ageMap["$gte"])
	}
}

func TestQuerySpecFromProto_ConvertsAllFields(t *testing.T) {
	filterObj, _ := document.NewObject(document.Field{Key: "status", Value: document.String("active")})
	limit := int32(5)
	skip := int32(2)

	spec := &veyrapb.QuerySpec{
		Filter: ObjectToProto(filterObj),
		Sort:   []*veyrapb.SortKeySpec{{Field: "age", Descending: true}},
		Limit:  &limit,
		Skip:   &skip,
	}

	q, err := QuerySpecFromProto(spec)
	if err != nil {
		t.Fatalf("QuerySpecFromProto() error: %v", err)
	}
	if q.Filter["status"] != "active" {
		t.Errorf("Filter.status = %v, want active", q.Filter["status"])
	}
	if q.Limit == nil || *q.Limit != 5 {
		t.Errorf("Limit = %v, want 5", q.Limit)
	}
	if q.Skip == nil || *q.Skip != 2 {
		t.Errorf("Skip = %v, want 2", q.Skip)
	}
	if len(q.Sort) != 1 || q.Sort[0].Field != "age" || !q.Sort[0].Descending {
		t.Errorf("Sort = %+v, want [{age true}]", q.Sort)
	}
}
