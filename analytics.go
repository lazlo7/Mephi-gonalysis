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

type job struct {
	samples []metricRequest
	result  chan analysis
}

// Each job contains a consistent snapshot from Redis.
func (a *analyzer) run() {
	for j := range a.jobs {
		var cpu, rps [windowSize + 1]float64
		n := len(j.samples)
		for i, m := range j.samples {
			cpu[i], rps[i] = *m.CPU, *m.RPS
		}
		j.result <- analysis{
			Timestamp: j.samples[n-1].Timestamp,
			Samples:   min(n, windowSize),
			CPU:       predict(cpu[:n]),
			RPS:       predict(rps[:n]),
		}
	}
}

func predict(values []float64) forecast {
	var f forecast
	if len(values) > windowSize {
		mean, stdDev := stats(values[:windowSize])
		f.Anomaly = math.Abs(values[windowSize]-mean) > 2*stdDev
		values = values[1:]
	}
	f.Prediction, _ = stats(values)
	return f
}

// Welford's algorithm computes the mean and variance in one pass.
func stats(values []float64) (float64, float64) {
	var mean, sumSquares float64
	for i, x := range values {
		delta := x - mean
		mean += delta / float64(i+1)
		sumSquares += delta * (x - mean)
	}
	return mean, math.Sqrt(sumSquares / float64(len(values)))
}
