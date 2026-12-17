package obs

import "github.com/prometheus/client_golang/prometheus"

// Counters carry bounded labels only: reason, type and namespace, never
// workload or pod names, whose number grows with the cluster and with every
// rollout (ISS-018). The workload is on every event and audit entry instead.
var (
	ActionsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_actions_total",
			Help: "Count of remediation actions by type, namespace, and workload",
		},
		[]string{"type", "namespace"},
	)

	IncidentsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_incidents_total",
			Help: "Count of incidents detected by reason, namespace, and workload",
		},
		[]string{"reason", "namespace"},
	)

	DedupSkippedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_dedup_skipped_total",
			Help: "Events skipped by deduplication",
		},
		[]string{"reason"},
	)

	RateLimitedTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "auto_agent_rate_limited_total",
			Help: "Actions blocked by the global rate limiter",
		},
	)

	LLMRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_llm_requests_total",
			Help: "LLM diagnosis requests by status",
		},
		[]string{"status"},
	)

	APIErrorsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_api_errors_total",
			Help: "Failed Kubernetes API reads by resource and reason (forbidden means RBAC does not grant it)",
		},
		[]string{"resource", "reason"},
	)
	HandlerErrorsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_handler_errors_total",
			Help: "Errors encountered in event handlers",
		},
		[]string{"handler", "error_type"},
	)

	// EvictionsBlockedTotal counts evictions a PodDisruptionBudget refused
	// (PLAN-002 10.6).
	EvictionsBlockedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_evictions_blocked_total",
			Help: "Evictions refused by a PodDisruptionBudget",
		},
		[]string{"namespace"},
	)

	WatcherQueueSeconds = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "auto_agent_watcher_queue_seconds",
		Help:    "Time from FIFO admission to dequeue, excluding rescan and handler time",
		Buckets: []float64{0.00001, 0.0001, 0.001, 0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 5},
	})
	WatcherOverflowTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "auto_agent_watcher_overflow_total", Help: "Pod updates deferred because the watcher queue reached its limit",
	})
	WatcherRetriesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "auto_agent_watcher_retries_total", Help: "Pod keys submitted for reconciliation during overflow rescans",
	})

	// EventsDroppedTotal counts events a node agent dropped because its
	// forward buffer was full while the controller was unreachable (ADR-001).
	EventsDroppedTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "auto_agent_events_dropped_total",
			Help: "Events dropped by a node agent because the forward buffer was full",
		},
	)

	ScalingDecisionsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_scaling_decisions_total",
			Help: "Scaling decisions made",
		},
		[]string{"direction", "namespace"},
	)

	AnomaliesDetectedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "auto_agent_anomalies_detected_total",
			Help: "Anomalies detected via CRD policies",
		},
		[]string{"policy", "namespace", "rule"},
	)

	InfoGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "auto_agent_info",
			Help: "Auto-agent build and config info",
		},
		[]string{"version", "mode"},
	)
)

// all lists every collector; init registers them and a test checks their labels.
func all() []prometheus.Collector {
	return []prometheus.Collector{ActionsTotal, IncidentsTotal, DedupSkippedTotal, RateLimitedTotal, LLMRequestsTotal,
		HandlerErrorsTotal, EvictionsBlockedTotal, WatcherQueueSeconds, WatcherOverflowTotal, WatcherRetriesTotal, EventsDroppedTotal, APIErrorsTotal, ScalingDecisionsTotal,
		AnomaliesDetectedTotal, InfoGauge}
}

func init() {
	prometheus.MustRegister(all()...)
}
