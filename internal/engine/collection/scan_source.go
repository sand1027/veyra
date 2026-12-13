package collection

import (
	"bytes"
	"context"
	"fmt"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
	"veyra/internal/engine/storage"
)

// scanSource adapts a filtered storage.Scanner into a
// query.DocumentSource, giving the real query engine
// (internal/engine/query, Milestone 5) a streaming collection-scan
// access path over the real storage engine (Milestone 3) — this is
// the integration point between the two milestones, used by
// Collections.Query below rather than materializing results the way
// Milestone 4's Find does.
type scanSource struct {
	scanner *storage.Scanner
	prefix  []byte
}

func (s *scanSource) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		if !s.scanner.Next() {
			return document.Document{}, false, nil
		}
		e := s.scanner.Entry()
		if !bytes.HasPrefix(e.Key, s.prefix) {
			continue
		}
		doc, err := document.UnmarshalDocument(e.Value)
		if err != nil {
			return document.Document{}, false, fmt.Errorf("collection: decoding stored document: %w", err)
		}
		return doc, true, nil
	}
}

func (s *scanSource) Close() error { return nil }

// NewScanSource returns a query.DocumentSource that streams every
// document currently in collectionName, for use with the
// internal/engine/query engine (see Collections.Query).
func (c *Collections) NewScanSource(ctx context.Context, collectionName string) (query.DocumentSource, error) {
	scanner, err := c.store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	return &scanSource{scanner: scanner, prefix: dataPrefix(collectionName)}, nil
}

// Query runs q (the real query engine's Query type, not the Milestone
// 4 Filter) against collectionName and returns a cursor. It uses a
// Ready index when one usefully covers the filter (see selectSource in
// index.go), falling back to a full collection scan otherwise.
func (c *Collections) Query(ctx context.Context, collectionName string, q query.Query, opts query.ExecuteOptions) (*query.Cursor, error) {
	src, _, err := c.selectSource(ctx, collectionName, q.Filter)
	if err != nil {
		return nil, err
	}
	return query.Execute(ctx, src, q, opts)
}

// Explain reports the plan query.Explain would produce for q against
// collectionName, with AccessPath corrected to reflect the actual
// index-vs-collection-scan decision made by selectSource (query.Explain
// itself has no idea indexes exist, by design — see
// docs/IMPLEMENTATION_CHECKLIST.md's Milestone 5 notes on the
// query/collection module boundary).
func (c *Collections) Explain(ctx context.Context, collectionName string, q query.Query, opts query.ExplainOptions) (*query.ExplainResult, error) {
	src, accessPath, err := c.selectSource(ctx, collectionName, q.Filter)
	if err != nil {
		return nil, err
	}
	result, err := query.Explain(ctx, src, q, opts)
	if result != nil {
		result.AccessPath = accessPath
	}
	return result, err
}
