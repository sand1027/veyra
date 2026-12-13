// Package tracing wires up OpenTelemetry for Veyra. At Milestone 1 the
// only exporter available is stdout (for local inspection) or none at
// all (the default, a true no-op tracer with zero overhead); exporters
// for a real collector are added when a milestone has spans worth
// shipping (the query engine's EXPLAIN(analyze) and replication paths
// are the first intended consumers, per QUERY_ENGINE_DESIGN.md §12 and
// SYSTEM_ARCHITECTURE.md).
package tracing

import (
	"context"
	"fmt"
	"io"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// Options configures the tracer provider New builds.
type Options struct {
	// ServiceName identifies this process in exported spans (e.g.
	// "veyra-server").
	ServiceName string
	// ServiceVersion is the running build's version string.
	ServiceVersion string
	// Exporter selects where spans go: "none" (default, true no-op) or
	// "stdout" (writes spans as JSON to Output, for local debugging).
	Exporter string
	// Output is where the "stdout" exporter writes; ignored otherwise.
	// Defaults to io.Discard if nil.
	Output io.Writer
}

// Provider wraps an OpenTelemetry TracerProvider along with a Shutdown
// method that flushes and releases its resources.
type Provider struct {
	tp       trace.TracerProvider
	shutdown func(context.Context) error
}

// Tracer returns a named tracer from the underlying provider, following
// OpenTelemetry convention (callers pass their own package path as name).
func (p *Provider) Tracer(name string) trace.Tracer {
	return p.tp.Tracer(name)
}

// Shutdown flushes any buffered spans and releases exporter resources.
// Safe to call even if New built a no-op provider.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p.shutdown == nil {
		return nil
	}
	return p.shutdown(ctx)
}

// New builds a Provider per opts and, as a side effect, registers it as
// the global OpenTelemetry tracer provider via otel.SetTracerProvider so
// third-party instrumented libraries pick it up automatically.
func New(opts Options) (*Provider, error) {
	switch opts.Exporter {
	case "", "none":
		tp := trace.NewNoopTracerProvider()
		otel.SetTracerProvider(tp)
		return &Provider{tp: tp}, nil

	case "stdout":
		out := opts.Output
		if out == nil {
			out = io.Discard
		}
		exporter, err := stdouttrace.New(
			stdouttrace.WithWriter(out),
			stdouttrace.WithPrettyPrint(),
		)
		if err != nil {
			return nil, fmt.Errorf("tracing: creating stdout exporter: %w", err)
		}

		res, err := resource.Merge(
			resource.Default(),
			resource.NewSchemaless(
				semconv.ServiceName(opts.ServiceName),
				semconv.ServiceVersion(opts.ServiceVersion),
			),
		)
		if err != nil {
			return nil, fmt.Errorf("tracing: building resource: %w", err)
		}

		sdktp := sdktrace.NewTracerProvider(
			sdktrace.WithBatcher(exporter),
			sdktrace.WithResource(res),
		)
		otel.SetTracerProvider(sdktp)
		return &Provider{tp: sdktp, shutdown: sdktp.Shutdown}, nil

	default:
		return nil, fmt.Errorf("tracing: unknown exporter %q (want none or stdout)", opts.Exporter)
	}
}
