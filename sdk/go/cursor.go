package veyra

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"google.golang.org/grpc"

	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// docStream is satisfied by both the Find and Aggregate server-streaming
// client types (both are, per the generated code, aliases of the same
// grpc.ServerStreamingClient[veyrapb.DocumentObject] instantiation).
type docStream = grpc.ServerStreamingClient[veyrapb.DocumentObject]

// Cursor iterates documents returned by Collection.Find or
// Collection.Aggregate. Not safe for concurrent use.
type Cursor struct {
	stream docStream
	cur    map[string]interface{}
	err    error
	done   bool
}

func newCursor(stream docStream) *Cursor {
	return &Cursor{stream: stream}
}

// Next advances the cursor to the next document, returning false when
// the stream is exhausted or an error occurred (check Err to tell
// which). It respects ctx's cancellation/deadline via the underlying
// gRPC stream.
func (c *Cursor) Next(ctx context.Context) bool {
	if c.done {
		return false
	}
	obj, err := c.stream.Recv()
	if err == io.EOF {
		c.done = true
		return false
	}
	if err != nil {
		c.done = true
		c.err = translateGRPCError(err)
		return false
	}
	m, err := protocol.ObjectToGo(obj)
	if err != nil {
		c.done = true
		c.err = fmt.Errorf("veyra: decoding document: %w", err)
		return false
	}
	c.cur = m
	return true
}

// Decode unmarshals the current document into out, which may be a
// *map[string]interface{} or a pointer to a struct with `json` tags
// (decoding goes through encoding/json, matching engine/document's
// JSON-compatible value model).
func (c *Cursor) Decode(out interface{}) error {
	if c.cur == nil {
		return fmt.Errorf("veyra: Decode called with no current document (call Next first)")
	}
	if m, ok := out.(*map[string]interface{}); ok {
		*m = c.cur
		return nil
	}
	b, err := json.Marshal(c.cur)
	if err != nil {
		return fmt.Errorf("veyra: re-marshaling document: %w", err)
	}
	return json.Unmarshal(b, out)
}

// Err returns the error, if any, that stopped iteration. Returns nil
// if the cursor was simply exhausted.
func (c *Cursor) Err() error { return c.err }

// Close releases resources held by the cursor. ctx is accepted for
// forward compatibility with a future server-side cursor-close
// notification; the current gRPC-streaming implementation has nothing
// extra to release beyond the stream itself, which cancellation of
// the original context already handles.
func (c *Cursor) Close(ctx context.Context) error {
	c.done = true
	return nil
}
