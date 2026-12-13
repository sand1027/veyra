package metrics

import (
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

func TestNew_RegistersExpectedMetrics(t *testing.T) {
	r := New()

	r.Up.Set(1)
	r.BuildInfo.WithLabelValues("v0.0.0-dev", "deadbeef", "go1.0").Set(1)
	r.HTTPRequestsTotal.WithLabelValues("/healthz", "GET", "200").Inc()
	r.HTTPRequestDuration.WithLabelValues("/healthz", "GET").Observe(0.001)

	families, err := r.Gatherer().Gather()
	if err != nil {
		t.Fatalf("Gather() error: %v", err)
	}

	names := map[string]bool{}
	for _, mf := range families {
		names[mf.GetName()] = true
	}

	for _, want := range []string{
		"veyra_up",
		"veyra_build_info",
		"veyra_http_requests_total",
		"veyra_http_request_duration_seconds",
	} {
		if !names[want] {
			t.Errorf("expected metric family %q to be registered, got families: %v", want, keys(names))
		}
	}
}

func TestUp_ReflectsProcessState(t *testing.T) {
	r := New()
	r.Up.Set(1)

	families, err := r.Gatherer().Gather()
	if err != nil {
		t.Fatalf("Gather() error: %v", err)
	}

	var got *dto.Metric
	for _, mf := range families {
		if mf.GetName() == "veyra_up" && len(mf.GetMetric()) > 0 {
			got = mf.GetMetric()[0]
		}
	}
	if got == nil {
		t.Fatal("veyra_up metric not found")
	}
	if got.GetGauge().GetValue() != 1 {
		t.Errorf("veyra_up = %v, want 1", got.GetGauge().GetValue())
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestGatherer_OutputIsPrometheusShaped(t *testing.T) {
	r := New()
	r.Up.Set(1)
	families, err := r.Gatherer().Gather()
	if err != nil {
		t.Fatalf("Gather() error: %v", err)
	}
	if len(families) == 0 {
		t.Fatal("expected at least one metric family")
	}
	for _, mf := range families {
		if strings.TrimSpace(mf.GetName()) == "" {
			t.Error("found metric family with empty name")
		}
	}
}
