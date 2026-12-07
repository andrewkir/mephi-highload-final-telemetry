package main

import "testing"

func TestWindow(t *testing.T) {
	rows := make([]Sample, 51)
	for i := range rows {
		rows[i] = Sample{RPS: 100, CPU: 40}
	}
	if a := analyze(rows[:50]); a.Ready || a.Anomaly {
		t.Fatal(a)
	}
	if a := analyze(rows); !a.Ready || a.Anomaly {
		t.Fatal(a)
	}
	rows[0].RPS = 200
	a := analyze(rows)
	if !a.Anomaly || a.Forecast != 102 || a.Count != 50 {
		t.Fatal(a)
	}
	// Population standard deviation of alternating 90 and 110 is 10.
	for i := 1; i < len(rows); i++ {
		rows[i].RPS = 90
		if i%2 == 0 {
			rows[i].RPS = 110
		}
	}
	rows[0].RPS = 120
	if analyze(rows).Anomaly {
		t.Fatal("threshold must be strictly greater than 2 sigma")
	}
	rows[0].RPS = 79
	if !analyze(rows).Anomaly {
		t.Fatal("low outlier missed")
	}
}
