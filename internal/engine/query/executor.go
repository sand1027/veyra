package query

import (
	"context"

	"veyra/internal/engine/document"
)

// Stats is the execution statistics for a query, per
// docs/QUERY_ENGINE_DESIGN.md §10. Available incrementally during
// cursor consumption (via Cursor.Stats) and finalized once the cursor
// is exhausted or closed.
type Stats struct {
	AccessPath        string
	DocumentsExamined int
	DocumentsReturned int
}

// Cursor is the result of executing a Query: pull documents via Next
// until it returns ok=false. A real Cursor is a thin façade over the
// stored procedure, used by both direct API consumers and — once the
// gRPC wire protocol exists (Milestone 9) — served as the streaming
// response to a Find RPC.
type Cursor struct {
	op         Operator
	examined   *int
	returned   int
	closed     bool
	accessPath string
}

// Execute compiles and runs q against source, returning a Cursor.
func Execute(ctx context.Context, source DocumentSource, q Query, opts ExecuteOptions) (*Cursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lp, err := Compile(q)
	if err != nil {
		return nil, err
	}
	op, examined, accessPath := plan(source, lp, opts)
	return &Cursor{op: op, examined: examined, accessPath: accessPath}, nil
}

// Next advances the cursor. ok is false once exhausted; err is
// non-nil on failure (including context cancellation).
func (c *Cursor) Next(ctx context.Context) (document.Document, bool, error) {
	if c.closed {
		return document.Document{}, false, nil
	}
	d, ok, err := c.op.Next(ctx)
	if err != nil {
		return document.Document{}, false, err
	}
	if ok {
		c.returned++
	}
	return d, ok, nil
}

// Close releases the cursor's underlying resources. Safe to call more
// than once.
func (c *Cursor) Close() error {
	if c.closed {
		return nil
	}
	c.closed = true
	return c.op.Close()
}

// Stats returns a snapshot of execution statistics so far.
func (c *Cursor) Stats() Stats {
	return Stats{
		AccessPath:        c.accessPath,
		DocumentsExamined: *c.examined,
		DocumentsReturned: c.returned,
	}
}

// Collect drains the cursor into a slice — a convenience for callers
// that want materialized results (tests, and any caller not yet
// speaking a streaming protocol). It always closes the cursor.
func Collect(ctx context.Context, c *Cursor) ([]document.Document, Stats, error) {
	defer c.Close()
	var out []document.Document
	for {
		d, ok, err := c.Next(ctx)
		if err != nil {
			return out, c.Stats(), err
		}
		if !ok {
			return out, c.Stats(), nil
		}
		out = append(out, d)
	}
}
