package query

import (
	"context"
	"fmt"
	"time"

	"veyra/internal/engine/document"
)

// ExplainResult is EXPLAIN's output, per
// docs/QUERY_ENGINE_DESIGN.md §11: the chosen access path and plan
// shape, plus real execution statistics if Analyze was requested.
type ExplainResult struct {
	AccessPath string
	Filter     string
	Sort       []SortKey
	Limit      *int
	Skip       *int

	// Analyze is non-nil only when ExplainOptions.Analyze was true —
	// the plan was actually executed to completion to gather these.
	Analyze  *Stats
	Duration time.Duration
}

// ExplainOptions configures Explain.
type ExplainOptions struct {
	// Analyze, if true, actually executes the plan (like
	// `EXPLAIN ANALYZE` in SQL systems) to report real document counts
	// and timing, not just the plan shape.
	Analyze bool
	Execute ExecuteOptions
}

// Explain reports the plan Execute would build for q against source,
// without consuming source unless Analyze is set.
func Explain(ctx context.Context, source DocumentSource, q Query, opts ExplainOptions) (*ExplainResult, error) {
	lp, err := Compile(q)
	if err != nil {
		return nil, err
	}

	result := &ExplainResult{
		AccessPath: AccessPathCollectionScan,
		Filter:     describeExpr(lp.Filter),
		Sort:       lp.Sort,
		Limit:      lp.Limit,
		Skip:       lp.Skip,
	}

	if !opts.Analyze {
		return result, nil
	}

	start := time.Now()
	cursor, err := Execute(ctx, source, q, opts.Execute)
	if err != nil {
		return nil, err
	}
	_, stats, err := Collect(ctx, cursor)
	result.Duration = time.Since(start)
	result.Analyze = &stats
	if err != nil {
		return result, err
	}
	return result, nil
}

// describeExpr renders expr as a compact, human/debug-readable string
// for EXPLAIN output and logs. Not meant to be re-parsed.
func describeExpr(e Expr) string {
	switch v := e.(type) {
	case AndExpr:
		if len(v.Clauses) == 0 {
			return "true"
		}
		return joinClauses("AND", v.Clauses)
	case OrExpr:
		return joinClauses("OR", v.Clauses)
	case NotExpr:
		return fmt.Sprintf("NOT(%s)", describeExpr(v.Expr))
	case ComparisonExpr:
		return fmt.Sprintf("%s %s %v", v.Field, v.Op, document.ToGo(v.Value))
	case InExpr:
		op := "$in"
		if v.Negate {
			op = "$nin"
		}
		values := make([]interface{}, len(v.Values))
		for i, val := range v.Values {
			values[i] = document.ToGo(val)
		}
		return fmt.Sprintf("%s %s %v", v.Field, op, values)
	default:
		return fmt.Sprintf("%T", e)
	}
}

func joinClauses(op string, clauses []Expr) string {
	s := "("
	for i, c := range clauses {
		if i > 0 {
			s += " " + op + " "
		}
		s += describeExpr(c)
	}
	return s + ")"
}
