package aggregation

import (
	"context"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// MatchStage implements $match: filters documents using the exact
// same filter grammar as Find (query.Parse/query.Evaluate) — the
// explicit integration point for "$match pushdown" described in
// docs/INDEXING_AND_AGGREGATION.md §9.3. engine/collection's
// Collections.Aggregate uses this stage's Filter both to select an
// accelerated source (an index scan, if one covers it) and, via this
// stage, to authoritatively re-validate every document from that
// source — the same narrow-then-verify pattern Collections.Query
// already uses for Find, reused rather than reinvented.
type MatchStage struct {
	Filter query.M
	expr   query.Expr
}

// NewMatchStage parses filter once so it is validated at pipeline
// compile time, not on first use.
func NewMatchStage(filter query.M) (*MatchStage, error) {
	expr, err := query.Parse(filter)
	if err != nil {
		return nil, err
	}
	return &MatchStage{Filter: filter, expr: expr}, nil
}

func (s *MatchStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	return &matchSource{input: input, expr: s.expr}, nil
}

type matchSource struct {
	input query.DocumentSource
	expr  query.Expr
}

func (s *matchSource) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		d, ok, err := s.input.Next(ctx)
		if err != nil || !ok {
			return document.Document{}, ok, err
		}
		matched, err := query.Evaluate(d, s.expr)
		if err != nil {
			return document.Document{}, false, err
		}
		if matched {
			return d, true, nil
		}
	}
}

func (s *matchSource) Close() error { return s.input.Close() }
