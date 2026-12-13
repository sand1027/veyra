package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/protocol/admin"
)

func TestHandleHealthz_ReturnsOK(t *testing.T) {
	reg := metrics.New()
	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	handler := NewHTTPHandler(logger, reg, true, adminDeps{})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var resp admin.HealthResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if resp.Status != admin.StatusOK {
		t.Errorf("status = %q, want ok", resp.Status)
	}
}

func TestHandleReadyz_ReturnsOK(t *testing.T) {
	reg := metrics.New()
	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	handler := NewHTTPHandler(logger, reg, true, adminDeps{})

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestHandleVersion_ReturnsBuildInfo(t *testing.T) {
	reg := metrics.New()
	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	handler := NewHTTPHandler(logger, reg, true, adminDeps{})

	req := httptest.NewRequest(http.MethodGet, "/version", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var resp admin.VersionResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if resp.APIVersion != admin.CurrentAPIVersion {
		t.Errorf("apiVersion = %q, want %q", resp.APIVersion, admin.CurrentAPIVersion)
	}
	if resp.GoVersion == "" {
		t.Error("goVersion should not be empty")
	}
}

func TestMetricsEndpoint_DisabledWhenConfigured(t *testing.T) {
	reg := metrics.New()
	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	handler := NewHTTPHandler(logger, reg, false, adminDeps{})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatal("expected /metrics to be unavailable when disabled")
	}
}

func TestMetricsEndpoint_ExposesPrometheusFormat(t *testing.T) {
	reg := metrics.New()
	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	handler := NewHTTPHandler(logger, reg, true, adminDeps{})

	// Generate at least one instrumented request before scraping, so
	// veyra_http_requests_total has a sample.
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "veyra_http_requests_total") {
		t.Errorf("expected /metrics output to contain veyra_http_requests_total, got:\n%s", body)
	}
}
