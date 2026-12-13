package collection

import (
	"context"

	"veyra/internal/engine/aggregation"
	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// Aggregate runs pipeline against collectionName's real stored
// documents. If the pipeline's first stage is $match, its filter is
// used to select the initial source exactly the way Query does (an
// index scan when one covers it, a collection scan otherwise) — the
// "$match pushdown" integration point from
// docs/INDEXING_AND_AGGREGATION.md §9.3. The $match stage itself still
// runs on top regardless (the same narrow-then-verify pattern already
// used by Query/Explain), so correctness never depends on the index
// selection being exact.
func (c *Collections) Aggregate(ctx context.Context, collectionName string, pipeline []aggregation.RawStage, opts aggregation.Options) ([]document.Document, error) {
	var initialFilter query.M
	if len(pipeline) > 0 {
		if m, ok := pipeline[0]["$match"]; ok {
			if asM, ok := m.(query.M); ok {
				initialFilter = asM
			} else if asMap, ok := m.(map[string]interface{}); ok {
				initialFilter = query.M(asMap)
			}
		}
	}

	src, _, err := c.selectSource(ctx, collectionName, initialFilter)
	if err != nil {
		return nil, err
	}

	compiled, err := aggregation.Compile(pipeline, opts)
	if err != nil {
		return nil, err
	}
	out, err := aggregation.Execute(ctx, src, compiled, opts)
	if err != nil {
		return nil, err
	}
	return aggregation.Collect(ctx, out)
}
