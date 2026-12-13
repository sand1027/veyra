package collection

import (
	"context"

	"veyra/internal/engine/document"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/query"
)

// CreateIndex, DropIndex, ListIndexes, and RebuildIndex are thin
// wrappers over engine/indexing, so callers only need to depend on
// engine/collection for the whole CRUD+query+index surface, per
// docs/IMPLEMENTATION_ROADMAP.md's module-boundary intent.
func (c *Collections) CreateIndex(ctx context.Context, def indexing.IndexDef) error {
	return indexing.CreateIndex(ctx, c.store, def)
}

func (c *Collections) DropIndex(ctx context.Context, collectionName, indexName string) error {
	return indexing.DropIndex(ctx, c.store, collectionName, indexName)
}

func (c *Collections) ListIndexes(ctx context.Context, collectionName string) ([]indexing.IndexDef, error) {
	return indexing.ListIndexes(ctx, c.store, collectionName)
}

func (c *Collections) RebuildIndex(ctx context.Context, collectionName, indexName string) error {
	return indexing.RebuildIndex(ctx, c.store, collectionName, indexName)
}

// selectSource is the integration point between the query engine
// (Milestone 5, which knows nothing about indexes) and the indexing
// engine (Milestone 6): given a query filter, it looks for a Ready
// index whose leading fields are all constrained by top-level equality
// clauses in the filter, per docs/QUERY_ENGINE_DESIGN.md §6.1's
// index-selection rule (longest matching prefix wins; ties broken by
// whichever is found first — a real selectivity-based tiebreak is
// future work once index statistics are more than approximate
// counts). If no index matches any prefix, it falls back to a plain
// collection scan — always correct, just not accelerated.
func (c *Collections) selectSource(ctx context.Context, collectionName string, filter query.M) (query.DocumentSource, string, error) {
	equalities := topLevelEqualities(filter)

	if len(equalities) > 0 {
		indexes, err := indexing.ReadyIndexesFor(ctx, c.store, collectionName)
		if err != nil {
			return nil, "", err
		}

		var best indexing.IndexDef
		var bestPrefix []byte
		bestMatched := 0
		for _, idx := range indexes {
			prefix, matched := indexing.EncodeEqualityPrefix(idx.Fields, equalities)
			if matched > bestMatched {
				best, bestPrefix, bestMatched = idx, prefix, matched
			}
		}

		if bestMatched > 0 {
			src, err := indexing.NewIndexScanSource(ctx, c.store, best, bestPrefix)
			if err != nil {
				return nil, "", err
			}
			return src, "INDEX_SCAN(" + best.Name + ")", nil
		}
	}

	src, err := c.NewScanSource(ctx, collectionName)
	if err != nil {
		return nil, "", err
	}
	return src, query.AccessPathCollectionScan, nil
}

// topLevelEqualities extracts field -> value for every top-level
// equality clause in filter (an AndExpr of ComparisonExpr{Op: OpEq},
// which is exactly what a filter like {"status": "active", "age": 30}
// or {"status": {"$eq": "active"}} parses to). Filters using $or,
// $not, or nested logical structure at the top level are not
// index-selected in this implementation — see
// docs/QUERY_ENGINE_DESIGN.md §6.3's documented $or simplification —
// and simply fall back to a collection scan, which is always correct.
func topLevelEqualities(filter query.M) map[string]document.Value {
	expr, err := query.Parse(filter)
	if err != nil {
		return nil
	}
	and, ok := expr.(query.AndExpr)
	if !ok {
		return nil
	}
	equalities := make(map[string]document.Value)
	for _, clause := range and.Clauses {
		cmp, ok := clause.(query.ComparisonExpr)
		if !ok || cmp.Op != query.OpEq {
			continue
		}
		equalities[cmp.Field] = cmp.Value
	}
	return equalities
}
