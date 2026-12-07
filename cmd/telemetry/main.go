package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"io"
	"log"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

var requests = promauto.NewCounterVec(prometheus.CounterOpts{Name: "telemetry_requests_total", Help: "Completed API requests."}, []string{"route", "status"})
var latency = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "telemetry_latency_seconds", Help: "Time to complete an API request.", Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 3}}, []string{"route"})
var anomalies = promauto.NewCounter(prometheus.CounterOpts{Name: "telemetry_anomalies_total", Help: "RPS anomalies after warm-up."})

type result struct {
	a   Analysis
	err error
}
type job struct {
	ctx    context.Context
	sample Sample
	done   chan result
}
type api struct {
	s    store
	jobs chan job
}

func (b api) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-b.jobs:
			a, err := b.s.append(j.ctx, j.sample)
			if err == nil && a.Anomaly {
				anomalies.Inc()
			}
			j.done <- result{a, err}
		}
	}
}

type endpoint func(http.ResponseWriter, *http.Request) int

func measured(route string, h endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		status := h(w, r)
		latency.WithLabelValues(route).Observe(time.Since(start).Seconds())
		requests.WithLabelValues(route, strconv.Itoa(status)).Inc()
	}
}
func respond(w http.ResponseWriter, code int, v any) int {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print(err)
	}
	return code
}
func fail(w http.ResponseWriter, code int, msg string) int {
	return respond(w, code, map[string]string{"error": msg})
}
func (b api) ingest(w http.ResponseWriter, r *http.Request) int {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	var input struct {
		Timestamp time.Time
		CPU, RPS  *float64
	}
	if err := d.Decode(&input); err != nil || d.Decode(&struct{}{}) != io.EOF || input.Timestamp.IsZero() || input.CPU == nil || input.RPS == nil || *input.CPU < 0 || *input.CPU > 100 || *input.RPS < 0 {
		return fail(w, 400, "expected timestamp (RFC3339), cpu (0..100) and nonnegative rps")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	j := job{ctx: ctx, sample: Sample{input.Timestamp, *input.CPU, *input.RPS}, done: make(chan result, 1)}
	select {
	case b.jobs <- j:
	default:
		return fail(w, 503, "worker queue full")
	}
	select {
	case v := <-j.done:
		if v.err != nil {
			return fail(w, 503, "storage unavailable")
		}
		return respond(w, 200, v.a)
	case <-ctx.Done():
		return fail(w, 503, "processing deadline exceeded")
	}
}
func (b api) latest(w http.ResponseWriter, r *http.Request) int {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	a, err := b.s.latest(ctx, r.URL.Query().Get("cache") != "off")
	if errors.Is(err, empty) {
		return fail(w, 404, "no samples yet")
	}
	if err != nil {
		return fail(w, 503, "storage unavailable")
	}
	return respond(w, 200, a)
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer db.Close()
	b := api{store{db}, make(chan job, 256)}
	for i := 0; i < 16; i++ {
		go b.work(ctx)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ingest", measured("/ingest", b.ingest))
	mux.HandleFunc("GET /analyze", measured("/analyze", b.latest))
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		c, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if db.Ping(c).Err() != nil {
			http.Error(w, "Redis unavailable", 503)
			return
		}
		w.WriteHeader(200)
	})
	profile := http.NewServeMux()
	profile.HandleFunc("/debug/pprof/profile", pprof.Profile)
	debug := &http.Server{Addr: "127.0.0.1:6060", Handler: profile, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := debug.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
	}()
	defer debug.Close()
	server := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ended := make(chan error, 1)
	go func() { ended <- server.ListenAndServe() }()
	select {
	case err := <-ended:
		log.Fatal(err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		log.Print(err)
	}
}
