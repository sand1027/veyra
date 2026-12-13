package query

import (
	"context"
	"fmt"
	"testing"

	"veyra/internal/engine/document"
)

func docsFromInts(t *testing.T, ids []string, ages []int64) []document.Document {
	t.Helper()
	docs := make([]document.Document, len(ids))
	for i := range ids {
		d, err := document.FromGoDocument(map[string]interface{}{"_id": ids[i], "age": ages[i]})
		if err != nil {
			t.Fatalf("building fixture: %v", err)
		}
		docs[i] = d
	}
	return docs
}

func idsOf(docs []document.Document) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = d.ID()
	}
	return out
}

func TestExecute_FilterOnly(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c"}, []int64{10, 20, 30})
	cursor, err := Execute(ctx, NewSliceSource(docs), Query{Filter: M{"age": M{"$gte": int64(20)}}}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, stats, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if got := idsOf(results); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("results = %v, want [b c]", got)
	}
	if stats.DocumentsExamined != 3 || stats.DocumentsReturned != 2 {
		t.Errorf("stats = %+v, want examined=3 returned=2", stats)
	}
	if stats.AccessPath != AccessPathCollectionScan {
		t.Errorf("AccessPath = %q, want %q", stats.AccessPath, AccessPathCollectionScan)
	}
}

func TestExecute_Sort(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c"}, []int64{30, 10, 20})

	ascending, err := Execute(ctx, NewSliceSource(docs), Query{Sort: []SortKey{{Field: "age"}}}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, ascending)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if got := idsOf(results); got[0] != "b" || got[1] != "c" || got[2] != "a" {
		t.Fatalf("ascending sort = %v, want [b c a]", got)
	}

	descending, err := Execute(ctx, NewSliceSource(docs), Query{Sort: []SortKey{{Field: "age", Descending: true}}}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err = Collect(ctx, descending)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if got := idsOf(results); got[0] != "a" || got[1] != "c" || got[2] != "b" {
		t.Fatalf("descending sort = %v, want [a c b]", got)
	}
}

func TestExecute_SkipAndLimit(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c", "d", "e"}, []int64{1, 2, 3, 4, 5})

	skip := 1
	limit := 2
	cursor, err := Execute(ctx, NewSliceSource(docs), Query{Skip: &skip, Limit: &limit}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if got := idsOf(results); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("skip=1,limit=2 = %v, want [b c]", got)
	}
}

func TestExecute_RejectsNegativeLimitAndSkip(t *testing.T) {
	ctx := context.Background()
	neg := -1
	if _, err := Execute(ctx, NewSliceSource(nil), Query{Limit: &neg}, ExecuteOptions{}); err == nil {
		t.Error("Execute() succeeded with a negative limit, want error")
	}
	if _, err := Execute(ctx, NewSliceSource(nil), Query{Skip: &neg}, ExecuteOptions{}); err == nil {
		t.Error("Execute() succeeded with a negative skip, want error")
	}
}

func TestExecute_CursorPagination_ResumeAfterID(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c", "d"}, []int64{1, 2, 3, 4})

	cursor, err := Execute(ctx, NewSliceSource(docs), Query{ResumeAfterID: "b"}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if got := idsOf(results); len(got) != 2 || got[0] != "c" || got[1] != "d" {
		t.Fatalf("ResumeAfterID=b results = %v, want [c d]", got)
	}
}

func TestExecute_ProjectionInclude(t *testing.T) {
	ctx := context.Background()
	d, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "name": "Alex", "age": int64(30)})

	cursor, err := Execute(ctx, NewSliceSource([]document.Document{d}), Query{
		Projection: &Projection{Include: true, Fields: []string{"name"}},
	}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	got := results[0]
	if _, ok := got.Get("name"); !ok {
		t.Error("expected 'name' to be included")
	}
	if _, ok := got.Get("age"); ok {
		t.Error("expected 'age' to be excluded by an inclusion projection")
	}
	if got.ID() != "1" {
		t.Error("expected _id to always be included")
	}
}

func TestExecute_ProjectionExclude(t *testing.T) {
	ctx := context.Background()
	d, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "name": "Alex", "age": int64(30)})

	cursor, err := Execute(ctx, NewSliceSource([]document.Document{d}), Query{
		Projection: &Projection{Include: false, Fields: []string{"age"}},
	}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	got := results[0]
	if _, ok := got.Get("name"); !ok {
		t.Error("expected 'name' to survive an exclusion projection")
	}
	if _, ok := got.Get("age"); ok {
		t.Error("expected 'age' to be excluded")
	}
}

func TestExecute_RespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	docs := docsFromInts(t, []string{"a", "b", "c"}, []int64{1, 2, 3})
	cursor, err := Execute(ctx, NewSliceSource(docs), Query{}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	if _, ok, err := cursor.Next(ctx); err != nil || !ok {
		t.Fatalf("first Next() = ok=%v err=%v", ok, err)
	}
	cancel()
	if _, _, err := cursor.Next(ctx); err == nil {
		t.Fatal("Next() after context cancellation succeeded, want error")
	}
}

func TestSortOp_EnforcesMemoryBudget(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c"}, []int64{1, 2, 3})

	cursor, err := Execute(ctx, NewSliceSource(docs), Query{Sort: []SortKey{{Field: "age"}}}, ExecuteOptions{SortMemoryBudget: 1})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	_, _, err = Collect(ctx, cursor)
	if err == nil {
		t.Fatal("Collect() succeeded despite a 1-byte sort memory budget, want ErrMemoryLimitExceeded")
	}
}

func TestExplain_WithoutAnalyze_DoesNotExecute(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b"}, []int64{1, 2})
	result, err := Explain(ctx, NewSliceSource(docs), Query{Filter: M{"age": int64(1)}}, ExplainOptions{Analyze: false})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if result.AccessPath != AccessPathCollectionScan {
		t.Errorf("AccessPath = %q, want %q", result.AccessPath, AccessPathCollectionScan)
	}
	if result.Analyze != nil {
		t.Error("Analyze should be nil when Analyze=false")
	}
	if result.Filter == "" {
		t.Error("expected a non-empty filter description")
	}
}

func TestExplain_WithAnalyze_ReportsRealStats(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b", "c"}, []int64{1, 2, 3})
	result, err := Explain(ctx, NewSliceSource(docs), Query{Filter: M{"age": M{"$gte": int64(2)}}}, ExplainOptions{Analyze: true})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if result.Analyze == nil {
		t.Fatal("expected Analyze to be populated")
	}
	if result.Analyze.DocumentsExamined != 3 || result.Analyze.DocumentsReturned != 2 {
		t.Errorf("Analyze = %+v, want examined=3 returned=2", result.Analyze)
	}
	if result.Duration < 0 {
		t.Error("expected a non-negative duration")
	}
}

func TestCursor_CloseIsIdempotentAndStopsIteration(t *testing.T) {
	ctx := context.Background()
	docs := docsFromInts(t, []string{"a", "b"}, []int64{1, 2})
	cursor, err := Execute(ctx, NewSliceSource(docs), Query{}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	if err := cursor.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if err := cursor.Close(); err != nil {
		t.Fatalf("second Close() error: %v", err)
	}
	_, ok, err := cursor.Next(ctx)
	if err != nil {
		t.Fatalf("Next() after Close() error: %v", err)
	}
	if ok {
		t.Error("Next() after Close() returned ok=true, want false")
	}
}

func TestExecute_CombinedPipeline_FilterSortSkipLimitProject(t *testing.T) {
	ctx := context.Background()
	// 10 documents, ages 0..9; filter age>=3, sort desc, skip 1, limit 2,
	// project only "age". Independently reasoned expected result:
	// matches after filter: ages 3..9 (ids c3..c9) = 7 docs
	// sorted desc by age: 9,8,7,6,5,4,3
	// skip 1: 8,7,6,5,4,3
	// limit 2: 8,7
	var docs []document.Document
	for i := 0; i < 10; i++ {
		d, _ := document.FromGoDocument(map[string]interface{}{
			"_id": fmt.Sprintf("doc-%d", i),
			"age": int64(i),
		})
		docs = append(docs, d)
	}

	skip := 1
	limit := 2
	cursor, err := Execute(ctx, NewSliceSource(docs), Query{
		Filter:     M{"age": M{"$gte": int64(3)}},
		Sort:       []SortKey{{Field: "age", Descending: true}},
		Skip:       &skip,
		Limit:      &limit,
		Projection: &Projection{Include: true, Fields: []string{"age"}},
	}, ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, _, err := Collect(ctx, cursor)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	age0, _ := results[0].Get("age")
	age1, _ := results[1].Get("age")
	a0, _ := age0.AsInt64()
	a1, _ := age1.AsInt64()
	if a0 != 8 || a1 != 7 {
		t.Errorf("ages = [%d %d], want [8 7]", a0, a1)
	}
	if _, ok := results[0].Get("name"); ok {
		t.Error("expected projection to have dropped any non-age, non-_id field")
	}
}
