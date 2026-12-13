package collection

import (
	"context"
	"fmt"
	"testing"

	"veyra/internal/engine/indexing"
	"veyra/internal/engine/query"
)

// benchSizes matches the "progressively larger datasets" requirement
// for Milestone 6's index benchmarks. Results are written to
// docs/benchmarks per Milestone 18's eventual publication step — this
// file only produces the raw, reproducible numbers via
// `go test -bench`; no number from here is asserted or claimed in any
// design document until that publication step runs them on record
// hardware (see docs/IMPLEMENTATION_CHECKLIST.md's note on this).
var benchSizes = []int{100, 1_000, 10_000}

func seedBenchCollection(b *testing.B, n int) *Collections {
	b.Helper()
	ctx := context.Background()
	store, err := openStorageForTest(ctx, b.TempDir())
	if err != nil {
		b.Fatalf("storage.Open() error: %v", err)
	}
	b.Cleanup(func() { store.Close() })
	c := New(store)

	for i := 0; i < n; i++ {
		status := "active"
		if i%7 == 0 {
			status = "inactive"
		}
		if _, err := c.InsertOne(ctx, "users", map[string]interface{}{
			"_id":    fmt.Sprintf("u%08d", i),
			"status": status,
			"age":    int64(i % 100),
		}); err != nil {
			b.Fatalf("InsertOne() error: %v", err)
		}
	}
	return c
}

// BenchmarkIndexedLookup_vs_CollectionScan directly compares an
// equality-filtered query's cost with and without a matching index, at
// each size in benchSizes — the "index benchmarks using progressively
// larger datasets" the project's testing strategy calls for.
func BenchmarkIndexedLookup_vs_CollectionScan(b *testing.B) {
	ctx := context.Background()
	q := query.Query{Filter: query.M{"status": "active", "age": int64(42)}}

	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("CollectionScan/n=%d", n), func(b *testing.B) {
			c := seedBenchCollection(b, n)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cursor, err := c.Query(ctx, "users", q, query.ExecuteOptions{})
				if err != nil {
					b.Fatalf("Query() error: %v", err)
				}
				if _, _, err := query.Collect(ctx, cursor); err != nil {
					b.Fatalf("Collect() error: %v", err)
				}
			}
		})

		b.Run(fmt.Sprintf("IndexScan/n=%d", n), func(b *testing.B) {
			c := seedBenchCollection(b, n)
			if err := c.CreateIndex(ctx, indexing.IndexDef{
				Name:       "by_status_age",
				Collection: "users",
				Fields:     []string{"status", "age"},
			}); err != nil {
				b.Fatalf("CreateIndex() error: %v", err)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cursor, err := c.Query(ctx, "users", q, query.ExecuteOptions{})
				if err != nil {
					b.Fatalf("Query() error: %v", err)
				}
				if _, _, err := query.Collect(ctx, cursor); err != nil {
					b.Fatalf("Collect() error: %v", err)
				}
			}
		})
	}
}

// BenchmarkCreateIndex measures backfill cost at each dataset size.
func BenchmarkCreateIndex(b *testing.B) {
	ctx := context.Background()
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				c := seedBenchCollection(b, n)
				b.StartTimer()
				if err := c.CreateIndex(ctx, indexing.IndexDef{
					Name:       "by_status",
					Collection: "users",
					Fields:     []string{"status"},
				}); err != nil {
					b.Fatalf("CreateIndex() error: %v", err)
				}
			}
		})
	}
}
