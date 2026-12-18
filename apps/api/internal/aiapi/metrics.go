package aiapi

import (
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// AI-module Prometheus metrics. Names are distinct from the core's
// deepwrite_http_*/deepwrite_auth_* series; all are registered once on the
// default registry so promhttp exposes them automatically. Labels are
// deliberately low-cardinality: no user/space ids, no raw prompts.
var (
	providerRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_provider_requests_total",
		Help: "Total upstream provider operations, by result.",
	}, []string{"provider", "operation", "result"})

	providerLatency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "deepwrite_provider_request_duration_seconds",
		Help:    "Upstream provider operation latency in seconds.",
		Buckets: prometheus.DefBuckets,
	}, []string{"provider", "operation"})

	providerErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_provider_errors_total",
		Help: "Upstream provider operation errors.",
	}, []string{"provider", "operation"})

	aiTokens = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_ai_tokens_total",
		Help: "Model tokens metered by the AI module, by kind and type.",
	}, []string{"provider", "kind", "type"})

	aiRuns = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_ai_runs_total",
		Help: "AI and ingestion runs reaching a terminal state.",
	}, []string{"kind", "status"})

	ragCacheEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_rag_cache_events_total",
		Help: "RAG cache lookups by cache and outcome.",
	}, []string{"cache", "result"})

	aiStreams = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "deepwrite_ai_streams_total",
		Help: "SSE generation streams by endpoint and terminal outcome.",
	}, []string{"endpoint", "result"})
)

func init() {
	for _, c := range []prometheus.Collector{
		providerRequests, providerLatency, providerErrors, aiTokens, aiRuns, ragCacheEvents, aiStreams,
	} {
		if err := prometheus.Register(c); err != nil {
			var are prometheus.AlreadyRegisteredError
			if !errors.As(err, &are) {
				panic(err)
			}
		}
	}
}

// observeProvider records one logical provider call (after retries/breaker).
func observeProvider(provider, operation string, duration time.Duration, err error) {
	result := "success"
	if err != nil {
		result = "error"
		providerErrors.WithLabelValues(provider, operation).Inc()
	}
	providerRequests.WithLabelValues(provider, operation, result).Inc()
	providerLatency.WithLabelValues(provider, operation).Observe(duration.Seconds())
}

// observeRAGCache records a RAG cache lookup outcome.
func observeRAGCache(cacheName string, hit bool) {
	result := "miss"
	if hit {
		result = "hit"
	}
	ragCacheEvents.WithLabelValues(cacheName, result).Inc()
}

// recordTokens records metered tokens.
func recordTokens(provider, kind string, prompt, completion int) {
	if prompt > 0 {
		aiTokens.WithLabelValues(provider, kind, "prompt").Add(float64(prompt))
	}
	if completion > 0 {
		aiTokens.WithLabelValues(provider, kind, "completion").Add(float64(completion))
	}
}

// recordRun records a terminal run status.
func recordRun(kind, status string) {
	aiRuns.WithLabelValues(kind, status).Inc()
}

// recordStream records a terminal SSE stream outcome.
func recordStream(endpoint, result string) {
	aiStreams.WithLabelValues(endpoint, result).Inc()
}
