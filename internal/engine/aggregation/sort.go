package aggregation

import (
	"context"
	"sort"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// SortSpec is one field's sort direction: 1 for ascending, -1 for
// descending, matching the Mongo-style $sort document convention
// ({"field": 1, "other": -1}).
type SortSpec struct {
	Field      string
	Descending bool
}

// SortStage implements $sort: a full in-memory sort, bounded by
// MemoryBudget — the same documented trade-off as the query engine's
// SortOp (fail clearly rather than spill to disk).
type SortStage struct {
	Keys         []SortSpec
	MemoryBudget int64
}

func (s *SortStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	budget := s.MemoryBudget
	if budget <= 0 {
		budget = DefaultMemoryBudget
	}

	var buffered []document.Document
	var usedBytes int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d, ok, err := input.Next(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if encoded, encErr := document.MarshalDocument(d); encErr == nil {
			usedBytes += int64(len(encoded))
		}
		if usedBytes > budget {
			return nil, ErrMemoryLimitExceeded
		}
		buffered = append(buffered, d)
	}

	sort.SliceStable(buffered, func(i, j int) bool {
		return lessByKeys(buffered[i], buffered[j], s.Keys)
	})

	return query.NewSliceSource(buffered), nil
}

func lessByKeys(a, b document.Document, keys []SortSpec) bool {
	for _, k := range keys {
		av, aok := a.Get(k.Field)
		bv, bok := b.Get(k.Field)
		if !aok || !bok {
			if aok != bok {
				if k.Descending {
					return bok
				}
				return !aok
			}
			continue
		}
		cmp, comparable := compareOrdered(av, bv)
		if !comparable || cmp == 0 {
			continue
		}
		if k.Descending {
			return cmp > 0
		}
		return cmp < 0
	}
	return false
}
