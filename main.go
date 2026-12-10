package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"
)

type metricRequest struct {
	Timestamp int64    `json:"timestamp"`
	CPU       *float64 `json:"cpu"`
	RPS       *float64 `json:"rps"`
}

func main() {
	a := &analyzer{
		samples: make(chan metricRequest),
		results: make(chan analysis),
	}
	go a.run()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("POST /metrics", a.receiveMetric)
	mux.HandleFunc("GET /analyze", a.analyze)

	server := &http.Server{
		Addr:         ":8080",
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

	a.samples <- m
	writeJSON(w, m)
}

func (a *analyzer) analyze(w http.ResponseWriter, _ *http.Request) {
	result := <-a.results
	if result.Samples == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, result)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("Sending JSON response: %v", err)
	}
}
