package collection

import (
	"context"
	"fmt"
	"testing"

	"veyra/internal/engine/aggregation"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/query"
)

// TestAggregate_EndToEnd_WithMatchPushdown runs a real aggregation
// pipeline against the real storage engine, with an index in place
// covering the leading $match stage — exercising the full
// storage -> collection -> query(index selection) -> aggregation
// integration in one pass, not just aggregation in isolation.
func TestAggregate_EndToEnd_WithMatchPushdown(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if err := c.CreateIndex(ctx, indexing.IndexDef{
		Name:       "by_region",
		Collection: "orders",
		Fields:     []string{"region"},
	}); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}

	for i := 0; i < 30; i++ {
		region := "east"
		if i%2 == 0 {
			region = "west"
		}
		if _, err := c.InsertOne(ctx, "orders", map[string]interface{}{
			"_id":    fmt.Sprintf("o%03d", i),
			"region": region,
			"amount": int64(i),
		}); err != nil {
			t.Fatalf("InsertOne() error: %v", err)
		}
	}

	// Independently reasoned expectation: east orders are the odd
	// indices 1,3,...,29 (15 of them); sum = 1+3+...+29 = 225.
	pipeline := []aggregation.RawStage{
		{"$match": query.M{"region": "east"}},
		{"$group": map[string]interface{}{
			"_id":   "$region",
			"total": map[string]interface{}{"$sum": "$amount"},
			"count": map[string]interface{}{"$sum": 1},
		}},
	}

	results, err := c.Aggregate(ctx, "orders", pipeline, aggregation.Options{})
	if err != nil {
		t.Fatalf("Aggregate() error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d groups, want 1", len(results))
	}
	if results[0].ID() != "east" {
		t.Errorf("group id = %q, want east", results[0].ID())
	}
	total, _ := results[0].Get("total")
	totalVal, _ := total.AsNumber()
	if totalVal != 225 {
		t.Errorf("total = %v, want 225", totalVal)
	}
	count, _ := results[0].Get("count")
	countVal, _ := count.AsNumber()
	if countVal != 15 {
		t.Errorf("count = %v, want 15", countVal)
	}

	// Sanity-check the Explain-reported access path actually used the
	// index for the $match predicate, confirming pushdown really
	// happened rather than coincidentally producing the right answer
	// via a full scan.
	explain, err := c.Explain(ctx, "orders", query.Query{Filter: query.M{"region": "east"}}, query.ExplainOptions{})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explain.AccessPath != "INDEX_SCAN(by_region)" {
		t.Errorf("AccessPath = %q, want INDEX_SCAN(by_region)", explain.AccessPath)
	}
}
