# Architecture Deep Dive

## Package Structure

```
cmd/auto-agent/main.go          Entry point: config, in-cluster clients, then run()
cmd/auto-agent/run.go           Dependency wiring, leader election, periodic loops
internal/
  alertmanager/client.go         Alertmanager API client
  crd/controller.go              CRD informer + parser
  crd/store.go                   In-memory CRD policy cache
  escalation/escalation.go       PagerDuty, OpsGenie, Email
  events/recorder.go             File-backed event ring buffer
  httpapi/http.go                HTTP server + REST API
  httpapi/terminal.go            kubectl-over-API
  httpapi/cost.go                Cost estimation + Kubecost/OpenCost
  httpapi/resources.go           Pod sizing analysis
  httpapi/slack_actions.go       Slack interactive callback
  httpapi/api_extended.go        Compliance, baselines, deploys, fixes
  httpapi/ui/index.html          Embedded dashboard (go:embed)
  integrations/gitops.go         GitHub/GitLab PR client
  integrations/tickets.go        GitHub Issues/Jira client
  kube/watcher.go                Pod + node informers with node-local filtering
  kube/handlers.go               CrashLoop, OOM, ImagePull, NotReady, Pending
  kube/handlers_extended.go      Init failure, ConfigError, RestartStorm
  kube/pod_extended.go           RunContainerError, DeadlineExceeded, etc.
  kube/nodes.go                  Node pressure + uncordon
  kube/node_extended.go          PIDPressure, NetworkUnavailable, ClockSkew
  kube/nodecheck.go              NodeNotReady from leader
  kube/scaler.go                 Auto-scaling with HPA awareness
  kube/anomalies.go              CRD-driven PromQL evaluation
  kube/workloads.go              Stuck rollout, evicted cleanup, endpoints
  kube/workload_extended.go      StatefulSet, DaemonSet, HPA, CronJob, Paused
  kube/jobs.go                   Failed Job/CronJob detection + cleanup
  kube/quotas.go                 ResourceQuota exhaustion
  kube/pvc.go                    PVC Pending detection
  kube/storage_network.go        PVC Lost, DNS, Ingress, LoadBalancer
  kube/security.go               Cert expiry, RBAC denied, webhook blocking
  kube/auditlog.go               Persistent audit log + blast radius + quiet hours
  kube/guardrails.go             Unified guardrail check (all 8 layers)
  kube/fixtracker.go             Verify actions actually fixed the problem
  kube/correlation.go            Deploy tracker (recent deploys for /api/deploys)
  kube/compliance.go             MTTR, remediation rate, compliance reports
  kube/learning.go               Baseline collection, threshold auto-tuning
  kube/dryrun.go                 Dry-run simulation logging
  kube/gitops_content.go         Memory bump patch generation
  kube/policycheck.go            CRD per-policy enforcement
  kube/selfcheck.go              Agent self-monitoring
  kube/retention.go              Log file cleanup
  kube/deps.go                   Dependency injection struct
  kube/helpers.go                Shared utilities
  leader/leader.go               Lease-based leader election
  llm/llm.go                    LLM API client
  logging/json.go               Structured JSON logging
  metrics/provider.go            Prometheus query provider
  obs/metrics.go                 Prometheus metric definitions
  policy/policy.go               Configuration from env vars
  policy/reload.go               ConfigMap hot-reload
  ratelimit/ratelimit.go         Deduplicator + ActionLimiter
  ratelimit/circuit.go           CircuitBreaker
  slack/slack.go                 Slack webhook + Block Kit
  storage/storage.go             Filesystem sink
  storage/s3sdk.go               AWS S3 sink
  webhook/validator.go           Admission webhook
```

## Event Flow

```
Pod status change (informer)
    │
    ▼
handlePodUpdate()
    ├── namespace allowed?
    ├── excluded annotation?
    ├── dedup check (workload-level)
    │
    ▼
runHandler() ── semaphore (max 20) + 60s timeout
    │
    ▼
handleCrashLoop() / handleOOM() / etc.
    ├── collect logs + events
    ├── persist to storage
    ├── tryFixAction()
    │       ├── mode check (observe/suggest/fix/dry-run)
    │       ├── checkGuardrails() (quiet/blast/CRD/breaker)
    │       ├── rate limiter
    │       ├── execute action
    │       ├── audit log
    │       └── FixTracker.RecordAction() → pending verification
    ├── LLM diagnosis
    ├── Slack post
    ├── Alertmanager fire
    ├── ticket create
    └── event recorder
```

The [watcher queue](../../internal/kube/watch_queue.go) coalesces updates
by object key. Workers read the latest cached state before deduplication.
Under pressure, pod updates trigger a coalesced cache rescan. Rescans wait
for queue space outside the informer callback. The local node key remains
eligible during pod saturation. A resolved or deleted pod can disappear
before reconciliation. The queue is in memory and does not retain an
event history.

The `auto_agent_watcher_queue_seconds` histogram measures the interval
between FIFO admission and dequeue. A duplicate update preserves the
original timestamp. This excludes time waiting for a rescan, time spent
in handlers and notification delivery. No workload names appear in labels.

Monitor `auto_agent_watcher_overflow_total` for deferred updates and
`auto_agent_watcher_retries_total` for keys resubmitted during rescans.
These counters measure different units. The event forwarding buffer has
its own `auto_agent_events_dropped_total` counter.

## Leader vs Per-Node

| Role | Responsibilities |
| --- | --- |
| Node DaemonSet | Watch local pods and the local node, report pressure, run probes, forward events and serve health endpoints. Node repairs require explicit opt-in. |
| Controller Deployment | Serve the dashboard and API. Standby controllers forward leader requests. Self-checks also run on standby. |
| Elected controller | Run scheduled cluster checks, scaling, cleanup and recovery checks. The leader handles approval decisions. |

[Lease election](../../internal/leader/leader.go) supplies a context for
each term. [Scheduled checks](../../cmd/auto-agent/run.go) stop starting
new work for that term when it ends. The controller rejoins the election.
Cancellation cannot undo a request already accepted by Kubernetes.

## Internal Components

### Safety Components

| Component | File | What it does |
|-----------|------|-------------|
| **BlastRadiusTracker** | `auditlog.go` | Tracks distinct namespaces per process in a rolling window. |
| **QuietHours** | `auditlog.go` | Parses `QUIET_HOURS` env (e.g., `"02:00-06:00"`) and blocks fix actions during maintenance windows. Supports overnight windows (`"22:00-06:00"`). |
| **CircuitBreaker** | `ratelimit/circuit.go` | Per-workload action counter. Trips after threshold (default 5) within window (default 1hr). Fires Alertmanager critical alert on trip. Auto-resets after window. |

### Intelligence Components

| Component | File | What it does |
|-----------|------|-------------|
| **DeployTracker** | `correlation.go` | Records deployment changes (image, revision, replicas) for `/api/deploys` and the Deploys tab. `ScanDeployments()` runs in the leader's job loop. Incidents are not linked to deploys (the unused `CorrelateIncident` was removed, ISS-095). |
| **ComplianceFromEvents** | `compliance.go` | Reads events and reports total incidents, auto-remediated, MTTR, remediation rate, incidents by reason/namespace. Available via `GET /api/compliance`. |
| **LearningMode** | `learning.go` | Samples CPU per workload from Prometheus. Computes avg, stddev, auto-tunes thresholds (avg + 2*stddev). Baselines are held in memory by the current startup configuration. `GetThreshold()` returns learned or global default. |
| **FixTracker** | `fixtracker.go` | Tracks repairs that request verification. Verifies recovery by checking Deployment ReadyReplicas. Resolves RS name → Deployment name. States: pending → fixed or not-fixed (15min timeout). |

## Data Persistence

| File | Contents | Survives restart |
|------|----------|-----------------|
| Process memory | Local rate, breaker and blast radius counters | No |
| `auto-agent-budgets` ConfigMap | Hourly policy reservations | Yes, while retained |
| `/var/log/auto-agent/events.jsonl` | Dashboard events (JSONL, loaded on startup) | Depends on volume and node placement |
| `/var/log/auto-agent/audit.jsonl` | Action audit log (action, result, mode) | Yes |
| `auto-agent-approvals` ConfigMap | Queued proposals and decisions | Yes, while the ConfigMap exists |
| `/var/log/auto-agent/<ns>/<workload>/...` | Incident log bundles (logs + events) | Yes |
