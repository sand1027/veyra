package aggregation

import (
	"context"
	"testing"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

func mustAggDoc(t *testing.T, fields map[string]interface{}) document.Document {
	t.Helper()
	if _, ok := fields["_id"]; !ok {
		fields["_id"] = document.NewID().String()
	}
	d, err := document.FromGoDocument(fields)
	if err != nil {
		t.Fatalf("building fixture document: %v", err)
	}
	return d
}

func runPipeline(t *testing.T, docs []document.Document, raw []RawStage) []document.Document {
	t.Helper()
	ctx := context.Background()
	pipeline, err := Compile(raw, Options{})
	if err != nil {
		t.Fatalf("Compile() error: %v", err)
	}
	out, err := Execute(ctx, query.NewSliceSource(docs), pipeline, Options{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	results, err := Collect(ctx, out)
	if err != nil {
		t.Fatalf("Collect() error: %v", err)
	}
	return results
}

func getString(t *testing.T, d document.Document, field string) string {
	t.Helper()
	v, ok := d.Get(field)
	if !ok {
		t.Fatalf("document missing field %q", field)
	}
	s, _ := v.AsString()
	return s
}

func getFloat(t *testing.T, d document.Document, field string) float64 {
	t.Helper()
	v, ok := d.Get(field)
	if !ok {
		t.Fatalf("document missing field %q", field)
	}
	f, _ := v.AsNumber()
	return f
}

// --- $match ---

func TestMatchStage_FiltersLikeFind(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"status": "active"}),
		mustAggDoc(t, map[string]interface{}{"status": "inactive"}),
	}
	results := runPipeline(t, docs, []RawStage{{"$match": query.M{"status": "active"}}})
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
}

// --- $project ---

func TestProjectStage_InclusionAndRename(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"name": "Alex", "age": int64(30), "country": "US"}),
	}
	results := runPipeline(t, docs, []RawStage{{"$project": map[string]interface{}{
		"name":     1,
		"location": "$country",
	}}})
	d := results[0]
	if getString(t, d, "name") != "Alex" {
		t.Error("expected name to be included")
	}
	if getString(t, d, "location") != "US" {
		t.Error("expected location to be a rename of country")
	}
	if _, ok := d.Get("age"); ok {
		t.Error("expected age to be excluded")
	}
}

func TestProjectStage_Exclusion(t *testing.T) {
	docs := []document.Document{mustAggDoc(t, map[string]interface{}{"name": "Alex", "age": int64(30)})}
	results := runPipeline(t, docs, []RawStage{{"$project": map[string]interface{}{"age": 0}}})
	d := results[0]
	if _, ok := d.Get("age"); ok {
		t.Error("expected age to be excluded")
	}
	if getString(t, d, "name") != "Alex" {
		t.Error("expected name to survive exclusion")
	}
}

func TestProjectStage_RejectsMixedInclusionExclusion(t *testing.T) {
	_, err := Compile([]RawStage{{"$project": map[string]interface{}{"a": 1, "b": 0}}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with mixed inclusion/exclusion, want error")
	}
}

// --- $sort ---

func TestSortStage_SingleField(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"n": int64(3)}),
		mustAggDoc(t, map[string]interface{}{"n": int64(1)}),
		mustAggDoc(t, map[string]interface{}{"n": int64(2)}),
	}
	results := runPipeline(t, docs, []RawStage{{"$sort": map[string]interface{}{"n": 1}}})
	want := []float64{1, 2, 3}
	for i, w := range want {
		if getFloat(t, results[i], "n") != w {
			t.Errorf("position %d = %v, want %v", i, getFloat(t, results[i], "n"), w)
		}
	}
}

func TestSortStage_MultiFieldOrderedList(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"status": "b", "n": int64(1)}),
		mustAggDoc(t, map[string]interface{}{"status": "a", "n": int64(2)}),
		mustAggDoc(t, map[string]interface{}{"status": "a", "n": int64(1)}),
	}
	results := runPipeline(t, docs, []RawStage{{"$sort": []interface{}{
		map[string]interface{}{"status": 1},
		map[string]interface{}{"n": 1},
	}}})
	// Expected: (a,1), (a,2), (b,1)
	if getString(t, results[0], "status") != "a" || getFloat(t, results[0], "n") != 1 {
		t.Errorf("position 0 wrong: %v", results[0])
	}
	if getString(t, results[1], "status") != "a" || getFloat(t, results[1], "n") != 2 {
		t.Errorf("position 1 wrong: %v", results[1])
	}
	if getString(t, results[2], "status") != "b" {
		t.Errorf("position 2 wrong: %v", results[2])
	}
}

func TestSortStage_RejectsAmbiguousMultiKeyMap(t *testing.T) {
	_, err := Compile([]RawStage{{"$sort": map[string]interface{}{"a": 1, "b": -1}}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with an ambiguous multi-key $sort map, want error")
	}
}

// --- $limit / $skip ---

func TestLimitSkipStages(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"n": int64(1)}),
		mustAggDoc(t, map[string]interface{}{"n": int64(2)}),
		mustAggDoc(t, map[string]interface{}{"n": int64(3)}),
		mustAggDoc(t, map[string]interface{}{"n": int64(4)}),
	}
	results := runPipeline(t, docs, []RawStage{
		{"$sort": map[string]interface{}{"n": 1}},
		{"$skip": 1},
		{"$limit": 2},
	})
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if getFloat(t, results[0], "n") != 2 || getFloat(t, results[1], "n") != 3 {
		t.Errorf("results = %v, want [2 3]", results)
	}
}

func TestLimitStage_RejectsNegative(t *testing.T) {
	_, err := Compile([]RawStage{{"$limit": -1}}, Options{})
	// Negative is accepted at compile time (stored as-is); rejected at Open.
	if err != nil {
		return
	}
	pipeline, _ := Compile([]RawStage{{"$limit": -1}}, Options{})
	ctx := context.Background()
	_, err = Execute(ctx, query.NewSliceSource(nil), pipeline, Options{})
	if err == nil {
		t.Fatal("Execute() succeeded with a negative $limit, want error")
	}
}

// --- $count ---

func TestCountStage(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"status": "active"}),
		mustAggDoc(t, map[string]interface{}{"status": "active"}),
		mustAggDoc(t, map[string]interface{}{"status": "inactive"}),
	}
	results := runPipeline(t, docs, []RawStage{
		{"$match": query.M{"status": "active"}},
		{"$count": "total"},
	})
	if len(results) != 1 {
		t.Fatalf("got %d output documents, want exactly 1", len(results))
	}
	if getFloat(t, results[0], "total") != 2 {
		t.Errorf("total = %v, want 2", getFloat(t, results[0], "total"))
	}
}

// --- $unwind ---

func TestUnwindStage(t *testing.T) {
	d := mustAggDoc(t, map[string]interface{}{
		"name": "Alex",
		"tags": []interface{}{"a", "b", "c"},
	})
	results := runPipeline(t, []document.Document{d}, []RawStage{{"$unwind": "$tags"}})
	if len(results) != 3 {
		t.Fatalf("got %d results, want 3", len(results))
	}
	for i, want := range []string{"a", "b", "c"} {
		if getString(t, results[i], "tags") != want {
			t.Errorf("result %d tags = %q, want %q", i, getString(t, results[i], "tags"), want)
		}
		if getString(t, results[i], "name") != "Alex" {
			t.Errorf("result %d lost the 'name' field", i)
		}
	}
}

func TestUnwindStage_SkipsNonArrayOrMissing(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"tags": "not-an-array"}),
		mustAggDoc(t, map[string]interface{}{"other": "field"}), // tags missing
		mustAggDoc(t, map[string]interface{}{"tags": []interface{}{"x"}}),
	}
	results := runPipeline(t, docs, []RawStage{{"$unwind": "$tags"}})
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1 (only the doc with an actual array)", len(results))
	}
}

// --- $group ---

func TestGroupStage_SumAvgMinMax(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"category": "a", "amount": int64(10)}),
		mustAggDoc(t, map[string]interface{}{"category": "a", "amount": int64(20)}),
		mustAggDoc(t, map[string]interface{}{"category": "b", "amount": int64(5)}),
	}
	results := runPipeline(t, docs, []RawStage{{"$group": map[string]interface{}{
		"_id":   "$category",
		"total": map[string]interface{}{"$sum": "$amount"},
		"avg":   map[string]interface{}{"$avg": "$amount"},
		"min":   map[string]interface{}{"$min": "$amount"},
		"max":   map[string]interface{}{"$max": "$amount"},
	}}})

	byID := map[string]document.Document{}
	for _, d := range results {
		byID[d.ID()] = d
	}
	if len(byID) != 2 {
		t.Fatalf("got %d groups, want 2", len(byID))
	}

	a := byID["a"]
	if getFloat(t, a, "total") != 30 {
		t.Errorf("group a total = %v, want 30", getFloat(t, a, "total"))
	}
	if getFloat(t, a, "avg") != 15 {
		t.Errorf("group a avg = %v, want 15", getFloat(t, a, "avg"))
	}
	if getFloat(t, a, "min") != 10 {
		t.Errorf("group a min = %v, want 10", getFloat(t, a, "min"))
	}
	if getFloat(t, a, "max") != 20 {
		t.Errorf("group a max = %v, want 20", getFloat(t, a, "max"))
	}

	b := byID["b"]
	if getFloat(t, b, "total") != 5 {
		t.Errorf("group b total = %v, want 5", getFloat(t, b, "total"))
	}
}

func TestGroupStage_SingleGroupWithNullKey(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"amount": int64(1)}),
		mustAggDoc(t, map[string]interface{}{"amount": int64(2)}),
		mustAggDoc(t, map[string]interface{}{"amount": int64(3)}),
	}
	results := runPipeline(t, docs, []RawStage{{"$group": map[string]interface{}{
		"_id":   nil,
		"total": map[string]interface{}{"$sum": "$amount"},
	}}})
	if len(results) != 1 {
		t.Fatalf("got %d groups, want 1 (nil key groups everything together)", len(results))
	}
	if getFloat(t, results[0], "total") != 6 {
		t.Errorf("total = %v, want 6", getFloat(t, results[0], "total"))
	}
}

func TestGroupStage_SumOfLiteralOneActsAsCount(t *testing.T) {
	docs := []document.Document{
		mustAggDoc(t, map[string]interface{}{"category": "a"}),
		mustAggDoc(t, map[string]interface{}{"category": "a"}),
		mustAggDoc(t, map[string]interface{}{"category": "b"}),
	}
	results := runPipeline(t, docs, []RawStage{{"$group": map[string]interface{}{
		"_id":   "$category",
		"count": map[string]interface{}{"$sum": 1},
	}}})
	byID := map[string]float64{}
	for _, d := range results {
		byID[d.ID()] = getFloat(t, d, "count")
	}
	if byID["a"] != 2 || byID["b"] != 1 {
		t.Errorf("counts = %v, want a=2 b=1", byID)
	}
}

func TestGroupStage_RejectsMissingID(t *testing.T) {
	_, err := Compile([]RawStage{{"$group": map[string]interface{}{"total": map[string]interface{}{"$sum": 1}}}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with a $group missing _id, want error")
	}
}

func TestGroupStage_RejectsUnknownAccumulator(t *testing.T) {
	_, err := Compile([]RawStage{{"$group": map[string]interface{}{
		"_id": "$category",
		"x":   map[string]interface{}{"$bogus": "$amount"},
	}}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with an unknown accumulator, want error")
	}
}

// --- Combinations ---

func TestPipeline_MatchGroupSortLimit(t *testing.T) {
	var docs []document.Document
	for i := 0; i < 20; i++ {
		status := "active"
		if i%2 == 0 {
			status = "inactive"
		}
		docs = append(docs, mustAggDoc(t, map[string]interface{}{
			"status": status,
			"region": []string{"east", "west"}[i%2],
			"amount": int64(i),
		}))
	}

	// Independently reasoned expectation: filter to active (odd i:
	// 1,3,...,19), group by region, sum amounts, sort by total desc.
	// region for odd i: i%2==1 -> west. So ALL active docs are in
	// "west" (since status active <=> i odd <=> region west, given how
	// the fixture is constructed) — one group, sum = 1+3+...+19 = 100.
	results := runPipeline(t, docs, []RawStage{
		{"$match": query.M{"status": "active"}},
		{"$group": map[string]interface{}{
			"_id":   "$region",
			"total": map[string]interface{}{"$sum": "$amount"},
		}},
		{"$sort": map[string]interface{}{"total": -1}},
	})
	if len(results) != 1 {
		t.Fatalf("got %d groups, want 1", len(results))
	}
	if results[0].ID() != "west" {
		t.Errorf("group id = %q, want west", results[0].ID())
	}
	if getFloat(t, results[0], "total") != 100 {
		t.Errorf("total = %v, want 100", getFloat(t, results[0], "total"))
	}
}

func TestMatchStage_RespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	docs := []document.Document{mustAggDoc(t, map[string]interface{}{"x": int64(1)}), mustAggDoc(t, map[string]interface{}{"x": int64(2)})}
	pipeline, err := Compile([]RawStage{{"$match": query.M{}}}, Options{})
	if err != nil {
		t.Fatalf("Compile() error: %v", err)
	}
	out, err := Execute(ctx, query.NewSliceSource(docs), pipeline, Options{})
	if err != nil {
		t.Fatalf("Execute() error: %v", err)
	}
	cancel()
	if _, _, err := out.Next(ctx); err == nil {
		t.Fatal("Next() after context cancellation succeeded, want error")
	}
}

func TestGroupStage_RespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var docs []document.Document
	for i := 0; i < 10; i++ {
		docs = append(docs, mustAggDoc(t, map[string]interface{}{"n": int64(i)}))
	}
	pipeline, err := Compile([]RawStage{{"$group": map[string]interface{}{"_id": nil, "total": map[string]interface{}{"$sum": "$n"}}}}, Options{})
	if err != nil {
		t.Fatalf("Compile() error: %v", err)
	}
	if _, err := Execute(ctx, query.NewSliceSource(docs), pipeline, Options{}); err == nil {
		t.Fatal("Execute() with an already-canceled context succeeded (via $group's eager Open), want error")
	}
}

func TestSortStage_MemoryLimitEnforced(t *testing.T) {
	var docs []document.Document
	for i := 0; i < 100; i++ {
		docs = append(docs, mustAggDoc(t, map[string]interface{}{"n": int64(i)}))
	}
	pipeline, err := Compile([]RawStage{{"$sort": map[string]interface{}{"n": 1}}}, Options{MemoryBudget: 1})
	if err != nil {
		t.Fatalf("Compile() error: %v", err)
	}
	ctx := context.Background()
	// SortStage.Open buffers and sorts eagerly (unlike $match/$limit/
	// $skip, which lazily wrap their input), so the memory-budget
	// error surfaces from Execute itself here, not from a later
	// Collect call.
	if _, err := Execute(ctx, query.NewSliceSource(docs), pipeline, Options{}); err == nil {
		t.Fatal("Execute() succeeded despite a 1-byte sort memory budget, want error")
	}
}

func TestCompile_RejectsUnknownStage(t *testing.T) {
	_, err := Compile([]RawStage{{"$bogus": nil}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with an unknown stage, want error")
	}
}

func TestCompile_RejectsMultiKeyStage(t *testing.T) {
	_, err := Compile([]RawStage{{"$match": query.M{}, "$sort": map[string]interface{}{"a": 1}}}, Options{})
	if err == nil {
		t.Fatal("Compile() succeeded with a two-key stage document, want error")
	}
}
