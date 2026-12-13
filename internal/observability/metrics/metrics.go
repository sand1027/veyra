// Package metrics defines Veyra's Prometheus metric registry and the
// process/server-level metrics available from Milestone 1 onward. Each
// later milestone (storage, query, CDC, replication, ...) registers its
// own metrics into the same Registry rather than creating a separate
// exposition endpoint, so /metrics always reflects the whole running
// process from one source of truth.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Registry holds every Prometheus collector Veyra exposes. It is built
// once at process startup and threaded through to whatever component
// needs to register or update a metric.
type Registry struct {
	registry *prometheus.Registry

	// HTTPRequestsTotal counts administrative/health HTTP requests by
	// route and status code.
	HTTPRequestsTotal *prometheus.CounterVec

	// HTTPRequestDuration observes administrative/health HTTP request
	// latency by route.
	HTTPRequestDuration *prometheus.HistogramVec

	// Up is 1 for as long as the process has completed startup; exported
	// so "is the server up" is itself a real scraped metric rather than
	// only inferred from scrape success/failure.
	Up prometheus.Gauge

	// BuildInfo carries static version/build metadata as label values
	// (Prometheus's standard pattern for exposing build info as a
	// constant gauge of value 1 with descriptive labels).
	BuildInfo *prometheus.GaugeVec
}

// New creates a Registry with Go runtime and process collectors plus
// Veyra's own metrics all registered. It never panics: duplicate
// registration or other setup failures are programmer errors caught by
// tests, not handled defensively at runtime.
func New() *Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector())
	reg.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	r := &Registry{
		registry: reg,
		HTTPRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "veyra",
			Subsystem: "http",
			Name:      "requests_total",
			Help:      "Total number of administrative/health HTTP requests.",
		}, []string{"route", "method", "status"}),
		HTTPRequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "veyra",
			Subsystem: "http",
			Name:      "request_duration_seconds",
			Help:      "Administrative/health HTTP request latency in seconds.",
			Buckets:   prometheus.DefBuckets,
		}, []string{"route", "method"}),
		Up: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "veyra",
			Name:      "up",
			Help:      "1 if the Veyra process has completed startup, 0 otherwise.",
		}),
		BuildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "veyra",
			Name:      "build_info",
			Help:      "Veyra build metadata; value is always 1, info carried in labels.",
		}, []string{"version", "commit", "go_version"}),
	}

	reg.MustRegister(
		r.HTTPRequestsTotal,
		r.HTTPRequestDuration,
		r.Up,
		r.BuildInfo,
	)

	return r
}

// Gatherer exposes the underlying prometheus.Gatherer for wiring into an
// HTTP handler (promhttp.HandlerFor) without leaking the concrete
// *prometheus.Registry type to callers that only need to gather.
func (r *Registry) Gatherer() prometheus.Gatherer {
	return r.registry
}

// Registerer exposes the underlying prometheus.Registerer so later
// milestones can register additional collectors (storage, query engine,
// CDC, replication, ...) into this same registry.
func (r *Registry) Registerer() prometheus.Registerer {
	return r.registry
}
