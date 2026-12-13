package collection

import (
	"context"
	"testing"

	"veyra/internal/engine/query"
)

// TestQueryEngine_EndToEnd exercises the real stack: storage.Storage
// (Milestone 3) -> collection.Collections (Milestone 4) ->
// query.Execute/Explain (Milestone 5) — not slice-backed fixtures,
// confirming the query engine actually works against real on-disk
// data, including after a flush.
func TestQueryEngine_EndToEnd(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	for i := 0; i < 20; i++ {
		age := int64(i)
		status := "active"
		if i%2 == 0 {
			status = "inactive"
		}
		if _, err := c.InsertOne(ctx, "users", map[string]interface{}{
			"_id":    sprintID(i),
			"age":    age,
			"status": status,
		}); err != nil {
			t.Fatalf("InsertOne() error: %v", err)
		}
	}

	limit := 3
	cursor, err := c.Query(ctx, "users", query.Query{
		Filter: query.M{"status": "active", "age": query.M{"$gte": int64(10)}},
		Sort:   []query.SortKey{{Field: "age", Descending: true}},
		Limit:  &limit,
	}, query.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Query() error: %v", err)
	}
	results, stats, err := query.Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}

	// Independently reasoned expected result: active ages are the odd
	// numbers 1,3,...,19; of those, >=10 gives 11,13,15,17,19; sorted
	// desc and limited to 3: 19,17,15.
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3", len(results))
	}
	wantAges := []int64{19, 17, 15}
	for i, want := range wantAges {
		v, ok := results[i].Get("age")
		if !ok {
			t.Fatalf("result %d missing age field", i)
		}
		got, _ := v.AsInt64()
		if got != want {
			t.Errorf("result %d age = %d, want %d", i, got, want)
		}
	}
	if stats.AccessPath != query.AccessPathCollectionScan {
		t.Errorf("AccessPath = %q, want %q", stats.AccessPath, query.AccessPathCollectionScan)
	}
	if stats.DocumentsExamined != 20 {
		t.Errorf("DocumentsExamined = %d, want 20 (full collection scan)", stats.DocumentsExamined)
	}

	explain, err := c.Explain(ctx, "users", query.Query{Filter: query.M{"status": "active"}}, query.ExplainOptions{Analyze: true})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explain.Analyze == nil {
		t.Fatal("expected Explain with Analyze=true to populate Analyze stats")
	}
	if explain.Analyze.DocumentsReturned != 10 {
		t.Errorf("Explain Analyze.DocumentsReturned = %d, want 10 (half of 20 are active)", explain.Analyze.DocumentsReturned)
	}
}

func sprintID(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return "id-0" + string(digits[i])
	}
	return "id-" + string(digits[i/10]) + string(digits[i%10])
}
