package tracing

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestNew_NoneExporterProducesWorkingNoopTracer(t *testing.T) {
	p, err := New(Options{ServiceName: "test", Exporter: "none"})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	defer p.Shutdown(context.Background())

	tracer := p.Tracer("test-component")
	_, span := tracer.Start(context.Background(), "op")
	span.End()
	// No assertion beyond "doesn't panic": a no-op tracer's contract is
	// simply that it's safe to use and produces no exported data.
}

func TestNew_StdoutExporterWritesSpans(t *testing.T) {
	var buf bytes.Buffer
	p, err := New(Options{
		ServiceName: "test",
		Exporter:    "stdout",
		Output:      &buf,
	})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}

	tracer := p.Tracer("test-component")
	_, span := tracer.Start(context.Background(), "test-operation")
	span.End()

	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() error: %v", err)
	}

	if !strings.Contains(buf.String(), "test-operation") {
		t.Errorf("expected exported span to contain operation name, got: %s", buf.String())
	}
}

func TestNew_RejectsUnknownExporter(t *testing.T) {
	if _, err := New(Options{Exporter: "jaeger"}); err == nil {
		t.Fatal("New() succeeded with unknown exporter, want error")
	}
}

func TestShutdown_SafeOnNoopProvider(t *testing.T) {
	p, err := New(Options{Exporter: "none"})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown() on noop provider returned error: %v", err)
	}
}
