// Package server implements veyra-server's process lifecycle and its
// administrative/health HTTP surface. The data-plane gRPC service is
// added in a later milestone (API_AND_SDK_SPEC.md §1); this package is
// deliberately scoped to what Milestone 1 needs: a server that starts,
// reports health, exposes metrics, and shuts down cleanly.
package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"veyra/internal/buildinfo"
	"veyra/internal/observability/metrics"
	"veyra/internal/protocol/admin"
)

// NewHTTPHandler builds the administrative HTTP handler: /healthz,
// /readyz, /version, (if enabled) /metrics, and — Milestone 13 —
// the authenticated /admin/v1/* administrative API (admin_http.go).
// Every route is wrapped with request logging and metrics
// instrumentation so operational visibility is uniform across the
// surface, not bolted onto individual handlers.
func NewHTTPHandler(logger *slog.Logger, reg *metrics.Registry, metricsEnabled bool, deps adminDeps) http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /healthz", instrument(reg, "/healthz", http.HandlerFunc(handleHealthz)))
	mux.Handle("GET /readyz", instrument(reg, "/readyz", http.HandlerFunc(handleReadyz)))
	mux.Handle("GET /version", instrument(reg, "/version", http.HandlerFunc(handleVersion)))

	if metricsEnabled {
		mux.Handle("GET /metrics", promhttp.HandlerFor(reg.Gatherer(), promhttp.HandlerOpts{}))
	}

	registerAdminRoutes(mux, reg, deps)

	return withRequestLogging(logger, mux)
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, admin.HealthResponse{Status: admin.StatusOK})
}

// handleReadyz reports readiness. In Milestone 1 there are no subsystems
// (storage, replication, ...) to check yet, so readiness is equivalent
// to liveness; the "checks" map is wired up now so later milestones add
// entries here instead of redesigning the response shape.
func handleReadyz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, admin.HealthResponse{
		Status: admin.StatusOK,
		Checks: map[string]admin.HealthStatus{},
	})
}

func handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, admin.VersionResponse{
		Version:    buildinfo.Version,
		Commit:     buildinfo.Commit,
		GoVersion:  buildinfo.GoVersion(),
		APIVersion: admin.CurrentAPIVersion,
	})
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// statusRecorder captures the status code written by downstream handlers
// so instrumentation middleware can label metrics/logs with it; plain
// http.ResponseWriter does not expose what was written.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func instrument(reg *metrics.Registry, route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		duration := time.Since(start).Seconds()

		reg.HTTPRequestsTotal.WithLabelValues(route, r.Method, statusLabel(rec.status)).Inc()
		reg.HTTPRequestDuration.WithLabelValues(route, r.Method).Observe(duration)
	})
}

func statusLabel(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	default:
		return "5xx"
	}
}

func withRequestLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		logger.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"remote_addr", r.RemoteAddr,
		)
	})
}
