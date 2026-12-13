package collection

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"veyra/internal/engine/document"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/query"
)

// TestIndexedQuery_MatchesCollectionScanResults is the "compare
// indexed query results with collection scan results" test required
// by the project's Milestone 6 testing strategy: it runs the exact
// same filter twice — once with a Ready index in place (so the
// planner in index.go's selectSource picks INDEX_SCAN), once after
// dropping that index (forcing COLLECTION_SCAN) — and asserts the
// resulting document sets are identical.
func TestIndexedQuery_MatchesCollectionScanResults(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	for i := 0; i < 200; i++ {
		status := "active"
		if i%3 == 0 {
			status = "inactive"
		}
		if _, err := c.InsertOne(ctx, "users", map[string]interface{}{
			"_id":    fmt.Sprintf("u%04d", i),
			"status": status,
			"age":    int64(i % 50),
		}); err != nil {
			t.Fatalf("InsertOne() error: %v", err)
		}
	}

	q := query.Query{Filter: query.M{"status": "active", "age": int64(10)}}

	// Without an index: forces COLLECTION_SCAN.
	explainBefore, err := c.Explain(ctx, "users", q, query.ExplainOptions{})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explainBefore.AccessPath != query.AccessPathCollectionScan {
		t.Fatalf("AccessPath before index creation = %q, want %q", explainBefore.AccessPath, query.AccessPathCollectionScan)
	}
	scanCursor, err := c.Query(ctx, "users", q, query.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Query() error: %v", err)
	}
	scanResults, _, err := query.Collect(ctx, scanCursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}

	// With a compound index covering both equality-filtered fields:
	// forces INDEX_SCAN.
	if err := c.CreateIndex(ctx, indexing.IndexDef{
		Name:       "by_status_age",
		Collection: "users",
		Fields:     []string{"status", "age"},
	}); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}

	explainAfter, err := c.Explain(ctx, "users", q, query.ExplainOptions{})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explainAfter.AccessPath != "INDEX_SCAN(by_status_age)" {
		t.Fatalf("AccessPath after index creation = %q, want INDEX_SCAN(by_status_age)", explainAfter.AccessPath)
	}
	indexCursor, err := c.Query(ctx, "users", q, query.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Query() error: %v", err)
	}
	indexResults, indexStats, err := query.Collect(ctx, indexCursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}

	if len(scanResults) == 0 {
		t.Fatal("test fixture produced zero matches; the comparison below would be vacuous")
	}
	if len(scanResults) != len(indexResults) {
		t.Fatalf("result count mismatch: collection scan found %d, index scan found %d", len(scanResults), len(indexResults))
	}

	scanIDs := docIDs(scanResults)
	indexIDs := docIDs(indexResults)
	sort.Strings(scanIDs)
	sort.Strings(indexIDs)
	for i := range scanIDs {
		if scanIDs[i] != indexIDs[i] {
			t.Fatalf("result sets differ at position %d: scan=%q index=%q (full: scan=%v index=%v)", i, scanIDs[i], indexIDs[i], scanIDs, indexIDs)
		}
	}

	// The index scan should examine far fewer documents than the full
	// 200-document collection scan would have (it should essentially
	// only touch matching index entries), confirming the index is
	// actually being used for selectivity, not just labeled as such.
	if indexStats.DocumentsExamined >= 200 {
		t.Errorf("index scan examined %d documents, expected substantially fewer than the full collection (200)", indexStats.DocumentsExamined)
	}
}

func docIDs(docs []document.Document) []string {
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID()
	}
	return ids
}
