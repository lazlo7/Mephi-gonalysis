package main

import "math"

const windowSize = 50

type analysis struct {
	Timestamp int64    `json:"timestamp"`
	Samples   int      `json:"samples"`
	CPU       forecast `json:"cpu"`
	RPS       forecast `json:"rps"`
}

type forecast struct {
	Prediction float64 `json:"prediction"`
	Anomaly    bool    `json:"anomaly"`
}

type analyzer struct {
	samples chan metricRequest
	results chan analysis
}

// One goroutine owns both windows. Readers get a copy of the latest result.
func (a *analyzer) run() {
	var cpu, rps window
	var latest analysis
	for {
		select {
		case m := <-a.samples:
			latest.Timestamp = m.Timestamp
			latest.CPU = cpu.add(*m.CPU)
			latest.RPS = rps.add(*m.RPS)
			latest.Samples = cpu.count
		case a.results <- latest:
		}
	}
}

type window struct {
	values [windowSize]float64
	count  int
	next   int
	mean   float64
	stdDev float64
}

func (w *window) add(value float64) forecast {
	// Compare against the previous window before updating the forecast.
	// This is |z| > 2 without dividing by zero for a constant window.
	anomaly := w.count == windowSize && math.Abs(value-w.mean) > 2*w.stdDev

	w.values[w.next] = value
	w.next = (w.next + 1) % windowSize
	if w.count < windowSize {
		w.count++
	}

	// Welford's algorithm computes the mean and variance in one pass.
	var mean, sumSquares float64
	for i, x := range w.values[:w.count] {
		delta := x - mean
		mean += delta / float64(i+1)
		sumSquares += delta * (x - mean)
	}
	w.mean = mean
	w.stdDev = math.Sqrt(sumSquares / float64(w.count))
	return forecast{Prediction: mean, Anomaly: anomaly}
}
