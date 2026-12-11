package main

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	requests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "gonalysis_http_requests_total",
		Help: "Completed requests to the data endpoints.",
	}, []string{"route", "code"})
	duration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "gonalysis_http_request_duration_seconds",
		Help:    "Time spent handling a data request in seconds.",
		Buckets: []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 5},
	}, []string{"route"})
	anomalies = promauto.NewCounter(prometheus.CounterOpts{
		Name: "gonalysis_anomalies_total",
		Help: "Samples flagged for CPU, RPS or both.",
	})
	cacheLookups = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "gonalysis_cache_lookups_total",
		Help: "Redis analysis cache lookups by outcome.",
	}, []string{"result"})
	cacheHits   = cacheLookups.WithLabelValues("hit")
	cacheMisses = cacheLookups.WithLabelValues("miss")
)

func instrument(route string, handler http.HandlerFunc) http.Handler {
	labels := prometheus.Labels{"route": route}
	counted := promhttp.InstrumentHandlerCounter(requests.MustCurryWith(labels), handler)
	return promhttp.InstrumentHandlerDuration(duration.MustCurryWith(labels), counted)
}
