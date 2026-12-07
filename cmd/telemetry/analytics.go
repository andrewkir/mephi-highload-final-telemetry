package main

import (
	"math"
	"time"
)

const window = 50

type Sample struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       float64   `json:"cpu"`
	RPS       float64   `json:"rps"`
}
type Analysis struct {
	Latest   Sample  `json:"latest"`
	Count    int     `json:"window_size"`
	Forecast float64 `json:"forecast_next_rps"`
	MeanCPU  float64 `json:"mean_cpu"`
	Ready    bool    `json:"baseline_ready"`
	Anomaly  bool    `json:"rps_anomaly"`
}

// Samples arrive newest first. Score the newest observation against its predecessors.
func analyze(rows []Sample) Analysis {
	a := Analysis{Latest: rows[0], Count: min(len(rows), window)}
	for _, s := range rows[:a.Count] {
		a.Forecast += s.RPS / float64(a.Count)
		a.MeanCPU += s.CPU / float64(a.Count)
	}
	if len(rows) <= window {
		return a
	}
	a.Ready = true
	var mean, sumSquares float64
	for i, s := range rows[1:] {
		delta := s.RPS - mean
		mean += delta / float64(i+1)
		sumSquares += delta * (s.RPS - mean)
	}
	a.Anomaly = math.Abs(rows[0].RPS-mean) > 2*math.Sqrt(sumSquares/window)
	return a
}
