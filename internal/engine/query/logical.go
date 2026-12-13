package query

// SortKey specifies one field to sort by.
type SortKey struct {
	Field      string
	Descending bool
}

// Projection shapes which fields a result document includes.
// Include=true means "only Fields"; Include=false means "every field
// except Fields". "_id" is always included regardless of an exclusion
// projection, matching common document-database convention.
type Projection struct {
	Include bool
	Fields  []string
}

// Query is the caller-facing query specification, per
// docs/QUERY_ENGINE_DESIGN.md §1. ResumeAfterID implements
// cursor-based pagination: when set, documents with _id <= this value
// are skipped, letting a caller resume a scan without recomputing an
// offset (and without the result shifting if documents are inserted
// behind the resume point) — distinct from Skip, which is a plain
// positional offset.
type Query struct {
	Filter        M
	Sort          []SortKey
	Projection    *Projection
	Limit         *int
	Skip          *int
	ResumeAfterID string
}

// LogicalPlan is the parsed, access-path-independent representation of
// a Query: Limit(Skip(Sort(Project-deferred(Filter(Scan))))). Built by
// Compile; consumed by Plan (planner.go) to produce a physical
// operator tree.
type LogicalPlan struct {
	Filter     Expr
	Sort       []SortKey
	Projection *Projection
	Limit      *int
	Skip       *int
	ResumeID   string
}

// Compile validates and converts a Query into a LogicalPlan.
func Compile(q Query) (LogicalPlan, error) {
	expr, err := Parse(q.Filter)
	if err != nil {
		return LogicalPlan{}, err
	}
	if q.Limit != nil && *q.Limit < 0 {
		return LogicalPlan{}, errNegativeLimit
	}
	if q.Skip != nil && *q.Skip < 0 {
		return LogicalPlan{}, errNegativeSkip
	}
	return LogicalPlan{
		Filter:     expr,
		Sort:       q.Sort,
		Projection: q.Projection,
		Limit:      q.Limit,
		Skip:       q.Skip,
		ResumeID:   q.ResumeAfterID,
	}, nil
}
