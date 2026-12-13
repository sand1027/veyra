package query

// AccessPathCollectionScan is the only access path available until
// Milestone 6 adds indexes and real index-selection logic
// (docs/QUERY_ENGINE_DESIGN.md §6.1). It is named as a constant now so
// EXPLAIN output and this package's planner hook point are already in
// their final shape, with "choose an index instead" being the only
// thing Milestone 6 needs to add to buildScan below.
const AccessPathCollectionScan = "COLLECTION_SCAN"

// ExecuteOptions configures plan execution.
type ExecuteOptions struct {
	// SortMemoryBudget bounds SortOp's buffering (DefaultSortMemoryBudget if <= 0).
	SortMemoryBudget int64
}

func (o ExecuteOptions) withDefaults() ExecuteOptions {
	if o.SortMemoryBudget <= 0 {
		o.SortMemoryBudget = DefaultSortMemoryBudget
	}
	return o
}

// plan builds the physical operator tree for lp over source, per
// docs/QUERY_ENGINE_DESIGN.md §6.4: Scan -> Filter -> Sort -> Skip ->
// Limit -> Project (projection always last, see physical.go's
// projectOp doc comment). It returns the root operator, a pointer to
// the scan's "documents examined" counter (for statistics), and the
// chosen access path name (always AccessPathCollectionScan at this
// milestone).
func plan(source DocumentSource, lp LogicalPlan, opts ExecuteOptions) (Operator, *int, string) {
	opts = opts.withDefaults()
	examined := new(int)

	var op Operator = &scanOp{src: source, resumeAfterID: lp.ResumeID, examined: examined}
	accessPath := AccessPathCollectionScan

	if !isTrivialFilter(lp.Filter) {
		op = &filterOp{input: op, expr: lp.Filter}
	}
	if len(lp.Sort) > 0 {
		op = &sortOp{input: op, keys: lp.Sort, memBudget: opts.SortMemoryBudget}
	}
	if lp.Skip != nil && *lp.Skip > 0 {
		op = &skipOp{input: op, n: *lp.Skip}
	}
	if lp.Limit != nil {
		op = &limitOp{input: op, n: *lp.Limit}
	}
	if lp.Projection != nil {
		op = &projectOp{input: op, proj: lp.Projection}
	}

	return op, examined, accessPath
}

func isTrivialFilter(e Expr) bool {
	and, ok := e.(AndExpr)
	return ok && len(and.Clauses) == 0
}
