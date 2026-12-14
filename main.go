package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
)

type metricRequest struct {
	Timestamp int64    `json:"timestamp"`
	CPU       *float64 `json:"cpu"`
	RPS       *float64 `json:"rps"`
}

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	a := &analyzer{
		db: redis.NewClient(&redis.Options{
			Addr:                  os.Getenv("REDIS_ADDR"),
			Password:              os.Getenv("REDIS_PASSWORD"),
			DialTimeout:           time.Second,
			DialerRetries:         1,
			ContextTimeoutEnabled: true,
			MaxRetries:            -1, // Replaying an append could duplicate a sample.
		}),
		cache: os.Getenv("CACHE_ENABLED") != "false",
		jobs:  make(chan job),
	}
	go a.run()

	// Profiling is opt-in and only available on a separate loopback listener.
	if os.Getenv("PPROF_ENABLED") == "true" {
		go func() {
			log.Printf("pprof: %v", http.ListenAndServe("127.0.0.1:6060", nil))
		}()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("GET /ready", a.ready)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.Handle("POST /metrics", instrument("/metrics", a.receiveMetric))
	mux.Handle("GET /analyze", instrument("/analyze", a.analyze))

	server := &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	log.Printf("Starting Gonalysis on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"status":"ok"}`)
}

func (a *analyzer) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if err := a.db.Ping(ctx).Err(); err != nil {
		http.Error(w, "Redis unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (a *analyzer) receiveMetric(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "request body exceeds 4096 bytes", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "cannot read request body", http.StatusBadRequest)
		}
		return
	}

	var m metricRequest
	if err := json.Unmarshal(body, &m); err != nil {
		http.Error(w, "expected a JSON metric object", http.StatusBadRequest)
		return
	}
	if m.Timestamp <= 0 || m.CPU == nil || *m.CPU < 0 || *m.CPU > 100 || m.RPS == nil || *m.RPS < 0 {
		http.Error(w, "expected timestamp > 0, cpu in [0, 100] and rps >= 0", http.StatusBadRequest)
		return
	}

	result, err := a.process(r.Context(), &m)
	if err != nil {
		unavailable(w, err)
		return
	}
	if result.CPU.Anomaly || result.RPS.Anomaly {
		anomalies.Inc()
	}
	writeJSON(w, m)
}

func (a *analyzer) analyze(w http.ResponseWriter, r *http.Request) {
	result, err := a.process(r.Context(), nil)
	if err != nil {
		unavailable(w, err)
		return
	}
	if result.Samples == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, result)
}

func unavailable(w http.ResponseWriter, err error) {
	log.Printf("Processing metrics: %v", err)
	http.Error(w, "analytics unavailable", http.StatusServiceUnavailable)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Sending JSON response: %v", err)
	}
}
