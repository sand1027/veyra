package server

import (
	"context"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
)

// DefaultRequestTimeout bounds a unary RPC that the client did not
// already attach its own deadline to — per
// docs/IMPLEMENTATION_ROADMAP.md Milestone 9's "request timeouts"
// requirement. Streaming RPCs (Find, Aggregate) are exempt: a
// legitimately large result set can take longer than this to fully
// stream, and the client's own context cancellation (always honored,
// per every engine package's context-aware design) is the right
// mechanism there, not a blanket server-side deadline.
const DefaultRequestTimeout = 30 * time.Second

// unaryTimeoutInterceptor attaches DefaultRequestTimeout to a unary
// call's context if the client didn't already set a deadline.
func unaryTimeoutInterceptor(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultRequestTimeout)
		defer cancel()
	}
	return handler(ctx, req)
}

// connectionTracker counts in-flight RPCs (a proxy for active
// connections/requests, per docs/IMPLEMENTATION_ROADMAP.md Milestone
// 9's "connection limits" and "graceful connection handling"
// requirements) and is what Milestone 13's administrative API will
// expose as a connection-count metric.
type connectionTracker struct {
	active int64
}

func (c *connectionTracker) Active() int64 { return atomic.LoadInt64(&c.active) }

func (c *connectionTracker) unaryInterceptor(ctx context.Context, req interface{}, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
	atomic.AddInt64(&c.active, 1)
	defer atomic.AddInt64(&c.active, -1)
	return handler(ctx, req)
}

func (c *connectionTracker) streamInterceptor(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	atomic.AddInt64(&c.active, 1)
	defer atomic.AddInt64(&c.active, -1)
	return handler(srv, ss)
}
