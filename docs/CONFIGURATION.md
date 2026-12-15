# Configuration reference

Every setting the agent reads, with its Helm value, allowed values, default
and effect. Node remediation and budget scope reviewed on 2026-12-15.
See the [upgrade checklist](GUIDE.md#45-upgrade-and-uninstall) before changing chart or image versions.

All variables are read in one place, `config.Load` in `internal/config`
(no other code calls `os.Getenv`; `TestNoEnvReadsOutsideConfig` enforces it).
`TestConfigReference_MatchesCodeAndChart` checks that documented variable
names agree with the loader and chart. See [chart-only values](#chart-values-that-shape-the-deployment)
for image selection and deployment options.

## How configuration reaches the agent

1. You set **Helm values** (`values.yaml` or `--set`).
2. The chart writes them into the **ConfigMap** `auto-agent-config` and the
   **Secret** `auto-agent-secrets` (both in the agent's namespace).
3. The DaemonSet and controller Deployment load both as **environment variables**. Anything in the
   chart's `env:` list is added on top and wins over the ConfigMap.
4. The agent reads the variables at startup. It has **no command-line flags**.

**Live reload.** These ConfigMap keys take effect within seconds, without a
restart: `AUTO_MODE`, `SCALE_CPU_THRESHOLD`, `MAX_SCALE_STEP`, `MAX_REPLICAS`,
`MIN_REPLICAS`, `COOLDOWN_UP`, `COOLDOWN_DOWN`, `WATCH_NAMESPACES`,
`FIX_NAMESPACES` (and the deprecated `NAMESPACE_ALLOWLIST`). An
invalid `AUTO_MODE` is ignored and the old mode stays. Every other key needs a
restart of the affected pods. Use Helm for `agent.nodeRemediation` to update the DaemonSet and RBAC together. Adding a
namespace to the fix ceiling also needs `helm upgrade`, which creates its write
Role.

**Reading the tables.** "env only" means there is no Helm value; set it with
the chart's `env:` list:

```yaml
env:
  - name: AUDIT_LOG_PATH
    value: /var/log/auto-agent/audit.jsonl
```

"Secret" means the chart stores it in `auto-agent-secrets`.

---

## Mode and scope

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `AUTO_MODE` | `agent.mode` | `observe`, `suggest`, `dry-run`, `fix` | `dry-run` | `observe`: alert only. `suggest`: alert and describe the fix. `dry-run`: record the exact fix in the dry-run log. `fix`: apply it through the gate. Invalid at startup means `observe`; invalid on reload is ignored. Live reload. | `internal/policy/policy.go` |
| `WATCH_NAMESPACES` | `agent.watchNamespaces` | comma-separated namespace names; empty, `*` or `all` for every namespace | empty | Where the agent reads, detects and reports, and what the dashboard and kubectl panel show (ADR-002). Empty watches every namespace except `kube-system`, `kube-public`, `kube-node-lease` and the agent's own. Live reload. | `internal/policy/scope.go` |
| `FIX_NAMESPACES` | `agent.fixNamespaces` | comma-separated namespace names | empty | Where the agent may act at install. The dashboard Settings tab replaces it later; the effective fix scope is always inside the ceiling. Outside it, every fix is only suggested. Live reload. | `internal/policy/scope.go` |
| `FIX_CEILING` | `agent.fixCeiling` (empty: `agent.fixNamespaces`) | comma-separated namespace names | the fix list | Where the chart renders write Roles, so the most the Settings tab can enable. Each namespace must exist at install. Needs a Helm upgrade to change. | `internal/policy/scope.go` |
| `FIX_ANYWHERE` | `rbac.fixAnywhere` | `true`, `false` | `false` | Renders one write ClusterRole, and the ceiling becomes every non-system namespace. A leaked token can then disrupt any namespace; the agent warns at every start. Needs a Helm upgrade to change. | `internal/policy/scope.go` |
| `NAMESPACE_ALLOWLIST` | removed from the chart (it fails with a pointer to the values above) | comma-separated namespace names | unset | Deprecated alias, read for one release: sets both `WATCH_NAMESPACES` and `FIX_NAMESPACES` when those are unset, with a warning. | `internal/policy/scope.go` |
| `EXCLUDED_ANNOTATION` | `agent.excludedAnnotation` | annotation key | `auto-agent.io/disable` | Pods carrying this annotation are ignored | `internal/policy/policy.go` |
| `DEDUP_TTL_SECONDS` | `agent.dedupTtlSeconds` | positive integer | `300` | The same problem on the same workload is reported once per window | `internal/policy/policy.go` |

## Guardrails

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `MAX_ACTIONS_PER_10M` | `agent.maxActionsPer10m` | positive integer | `10` | Fix attempts per process across workloads in a 10-minute window. Requires restart | `internal/policy/policy.go` |
| `BLAST_RADIUS_MAX_NAMESPACES` | `guardrails.blastRadiusMaxNamespaces` | positive integer | `5` | Distinct namespaces per process per hour before further actions are blocked | `cmd/auto-agent/run.go` |
| `HOUSEKEEPING_MAX_ACTIONS_PER_10M` | `guardrails.housekeepingMaxPer10m` | positive integer | `10` | Cleanup actions per process per 10 minutes (evicted pods and old failed jobs). Housekeeping has its own budget and does not use the blast radius, the circuit breaker or the fix rate limit (ISS-025) | `cmd/auto-agent/run.go` |
| `CIRCUIT_BREAKER_THRESHOLD` | `guardrails.circuitBreakerThreshold` | positive integer | `5` | Attempts per workload per process per hour before the breaker trips and alerts | `cmd/auto-agent/run.go` |
| `QUIET_HOURS` | `guardrails.quietHours` | comma-separated `HH:MM-HH:MM` in UTC; windows may cross midnight | empty (none) | No actions inside these windows; detection and alerts continue | `cmd/auto-agent/run.go` |

## Scaling

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `SCALE_CPU_THRESHOLD` | `agent.cpuThreshold` | decimal, e.g. `0.8` | `0.8` | Average CPU utilisation above which to scale up. Scale-down happens below `0.3`. Live reload | `internal/policy/policy.go` |
| `SCALE_WINDOW` | `agent.scaleWindow` | duration, e.g. `5m` | `5m` | Time window for the CPU average | `internal/policy/policy.go` |
| `MAX_SCALE_STEP` | `agent.maxScaleStep` | positive integer | `2` | Replicas added per scale-up (scale-down removes 1). Live reload | `internal/policy/policy.go` |
| `MIN_REPLICAS` | `agent.minReplicas` | positive integer | `1` | Floor for scale-down. Live reload | `internal/policy/policy.go` |
| `MAX_REPLICAS` | `agent.maxReplicas` | positive integer | `50` | Cap for scale-up (a CRD policy can override it per workload). Live reload | `internal/policy/policy.go` |
| `COOLDOWN_UP` | `agent.cooldownUp` | duration | `2m` | Minimum time between scale-ups of one deployment. Live reload | `internal/policy/policy.go` |
| `COOLDOWN_DOWN` | `agent.cooldownDown` | duration | `10m` | Minimum time between scale-downs. Live reload | `internal/policy/policy.go` |
| `HPA_COEXISTENCE` | `agent.hpaCoexistence` | `true`, `false` | `true` | Skip deployments that already have a HorizontalPodAutoscaler | `internal/policy/policy.go` |
| `PROM_QUEUE_DEPTH` | `scalingGates.queueDepthQuery` | PromQL | empty | If any gate is set, scale-up needs CPU over the threshold **and** a gate returning > 0; empty gates: CPU alone decides | `internal/kube/scaler.go` |
| `PROM_ERROR_RATE` | `scalingGates.errorRateQuery` | PromQL | empty | As above | `internal/kube/scaler.go` |
| `PROM_P95_LATENCY` | `scalingGates.p95LatencyQuery` | PromQL | empty | As above | `internal/kube/scaler.go` |

## Metrics source

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `METRICS_PROVIDER` | `metricsProvider.type` | `prometheus`, `metrics-server` | code: `metrics-server`; chart: `prometheus` | Where CPU usage comes from | `internal/metrics/provider.go` |
| `PROMETHEUS_URL` | `metricsProvider.prometheusUrl` | URL | chart: in-cluster `prometheus-server.monitoring` | Prometheus endpoint (also checked by the self check) | `internal/metrics/provider.go`, `internal/kube/selfcheck.go` |

## Loop timing

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `SCALE_INTERVAL` | `loops.scaleInterval` | Go duration, e.g. `30s` | `30s` | Leader loop: scaling, anomalies, fix verification | `cmd/auto-agent/run.go` |
| `JOB_INTERVAL` | `loops.jobInterval` | Go duration | `2m` | Leader loop: jobs, rollouts, workloads, node checks | `cmd/auto-agent/run.go` |
| `QUOTA_INTERVAL` | `loops.quotaInterval` | Go duration | `5m` | Leader loop: quotas, baselines, storage, network, security, webhooks, RBAC | `cmd/auto-agent/run.go` |
| `HEALTH_INTERVAL` | `loops.healthInterval` | Go duration | `3m` | Self check on every pod | `cmd/auto-agent/run.go` |

## Notifications and diagnosis

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `SLACK_WEBHOOK_URL` | `slack.webhookUrl` (Secret) | Slack incoming webhook URL | empty (Slack off) | Incident messages, redacted | `cmd/auto-agent/run.go`, `internal/kube/selfcheck.go` |
| `SLACK_CHANNEL_WEBHOOKS` | `slack.channelWebhooks` (Secret) | `#channel=webhook` pairs, comma separated | empty | Webhooks for the channels an AutoRemediationPolicy names in `escalation.slackChannel`; an unlisted channel falls back to `SLACK_WEBHOOK_URL` | `cmd/auto-agent/run.go` (`newSlack`) |
| `SLACK_TIMEOUT_SEC` | `agent.slackTimeoutSec` | positive integer | `5` | Timeout for Slack calls | `internal/policy/policy.go` |
| `SLACK_SIGNING_SECRET` | `slack.signingSecret` (Secret) | Slack app signing secret | empty | Verifies Slack button callbacks; without it they get 503 | `internal/httpapi/http.go` |
| `ALERTMANAGER_URL` | `alertmanager.url` | URL | empty (off) | Sends `AutoAgentIncident` and `AutoAgentCircuitBreaker` alerts, annotations redacted | `cmd/auto-agent/run.go`, `internal/kube/selfcheck.go` |
| `LLM_ENABLED` | `llm.enabled` | `true`, `false` | `false` | Adds an LLM diagnosis to incidents; prompts are redacted | `internal/policy/policy.go` |
| `LLM_API_URL` | `llm.apiUrl` | OpenAI-compatible chat completions URL | chart: `https://llm-gateway.internal/v1/chat/completions` | LLM endpoint | `cmd/auto-agent/run.go` |
| `LLM_API_KEY` | none (Secret key, set it in the Secret) | API key | empty (LLM off) | LLM credential; the LLM is used only when enabled, URL and key are all set | `cmd/auto-agent/run.go` |
| `LLM_MODEL` | `llm.model` | model name | chart: `gpt-4o-mini` | Model to ask | `cmd/auto-agent/run.go` |
| `LLM_TIMEOUT_SEC` | `agent.llmTimeoutSec` | positive integer | `10` | Timeout for LLM calls | `internal/policy/policy.go` |

## Tickets and GitOps

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `TICKETS_ENABLED` | `tickets.enabled` | `true`, anything else is off | `false` | Create or update one ticket per incident key | `cmd/auto-agent/run.go` |
| `TICKETS_PROVIDER` | `tickets.provider` | `github`, `jira` | chart: `github` | Ticket backend; any other value means no tickets | `cmd/auto-agent/run.go` |
| `GITHUB_REPO` | `tickets.github.repo` | `owner/repo` | empty | Repository for GitHub issues | `cmd/auto-agent/run.go` |
| `GITHUB_TOKEN` | none (Secret key) | GitHub token | empty | Credential for GitHub issues | `cmd/auto-agent/run.go` |
| `JIRA_BASE_URL` | `tickets.jira.baseUrl` | URL | empty | Jira site | `cmd/auto-agent/run.go` |
| `JIRA_PROJECT_KEY` | `tickets.jira.projectKey` | project key, e.g. `OPS` | empty | Jira project | `cmd/auto-agent/run.go` |
| `JIRA_TOKEN` | none (Secret key) | Jira API token | empty | Jira credential | `cmd/auto-agent/run.go` |
| `JIRA_EMAIL` | none (Secret key) | email | empty | Jira user for the token | `cmd/auto-agent/run.go` |
| `GIT_TOKEN` | none (Secret key) | GitHub or GitLab token | empty (PRs off) | Credential for OOM memory-bump pull requests | `cmd/auto-agent/run.go` |
| `GITOPS_REPO` | `gitops.repo` | `owner/repo` or GitLab project | chart: placeholder | Repository for those pull requests; PRs need both token and repo | `cmd/auto-agent/run.go` |
| `GITOPS_BRANCH` | `gitops.branch` | branch name | chart: `main` | Base branch for the pull requests | `cmd/auto-agent/run.go` |
| `GITOPS_PROVIDER` | `gitops.provider` | `github`, `gitlab` | `github` (anything but `gitlab`) | Pull request host | `cmd/auto-agent/run.go` |
| `GITOPS_MODE` | `gitops.mode` | `pr`, `live` | `pr` (any other value: `pr`, with a warning) | `pr` opens a pull request for the OOM memory bump. **`live` commits it straight to `GITOPS_BRANCH` with no pull request and no review**; each commit passes the mutation gate (fix mode, fix scope, guardrails, rate limiter), is audited as `gitops_commit`, and the agent warns at startup (ISS-012) | `internal/kube/handlers.go` (`memoryBumpGitOps`) |
| `GITOPS_VALUES_FILE` | `gitops.valuesFile` | path in the repository | chart: `environments/prod/values.yaml` | The OOM pull request patches `<deployment>.resources.limits.memory` in this file when it holds exactly one such key; otherwise, or when empty, it proposes a standalone patch file and says why (ISS-032, ISS-083) | `internal/kube/handlers.go` (`memoryBumpChange`) |
| `GITOPS_AUTHOR_NAME` | `gitops.author.name` | name | empty | Commit author of those pull requests; used only together with the email, otherwise the token's user | `cmd/auto-agent/run.go` (`newGitOps`) |
| `GITOPS_AUTHOR_EMAIL` | `gitops.author.email` | email | empty | Commit author email | `cmd/auto-agent/run.go` (`newGitOps`) |

## Logs, audit and retention

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `LOG_STORE` | `logs.store` | `efs`, `s3`, `none` | filesystem when unset or unknown | Where incident log bundles go. `s3` without a bucket, or when S3 fails, falls back to `/var/log/auto-agent/s3mirror` | `internal/storage/storage.go`, `internal/kube/retention.go` |
| `LOG_EFS_PATH` | none (chart always passes `/var/log/auto-agent`) | container path | `/var/log/auto-agent` | Filesystem sink and retention directory. Must stay under `/var/log/auto-agent`, the only writable path. The host directory is `logs.efs.path` | `internal/storage/storage.go`, `internal/kube/retention.go` |
| `LOG_S3_BUCKET` | `logs.s3.bucket` | bucket name | empty | S3 bucket for log bundles | `internal/storage/storage.go` |
| `LOG_S3_PREFIX` | `logs.s3.prefix` | key prefix | empty | Key prefix in the bucket | `internal/storage/storage.go` |
| `LOG_RETENTION_DAYS` | `logs.retentionDays` | positive integer | `7` | Hourly cleanup deletes filesystem log bundles older than this | `internal/kube/retention.go` |
| `AUDIT_LOG_PATH` | env only | path under `/var/log/auto-agent` | `/var/log/auto-agent/audit.jsonl` | Audit log of every action, block and failure (JSON lines) | `cmd/auto-agent/run.go` |
| `LOG_FORMAT` | `logging.format` | `json`, anything else is off | `text` | **Almost no effect yet**: `json` only prints one startup line; the JSON logger is never used, so normal logs stay in klog format (ISS-032) | `internal/config/config.go` |
| `LOG_LEVEL` | `agent.logLevel` | `error`, `warn`, `info` (klog -v 0), `debug` (-v 4), `trace` (-v 6), or a number 0 to 10 | `info` | Sets klog verbosity at startup; anything else keeps the default and logs a warning | `internal/config/config.go` |

## Cost tab

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `KUBECOST_URL` | `cost.kubecostUrl` | URL | empty | Use Kubecost for prices (source `kubecost`) | `internal/httpapi/cost.go` |
| `OPENCOST_URL` | `cost.opencostUrl` | URL | empty | Use OpenCost when there is no Kubecost (source `opencost`) | `internal/httpapi/cost.go` |
| `COST_CPU_PER_HOUR` | `cost.cpuPerHour` | decimal | `0.05` | Price per core-hour; setting it marks the source `manual` | `internal/httpapi/cost.go` |
| `COST_MEM_PER_GIB_HOUR` | `cost.memPerGiBHour` | decimal | `0.005` | Price per GiB-hour | `internal/httpapi/cost.go` |
| `COST_CURRENCY` | `cost.currency` | currency code | `USD` | Currency label | `internal/httpapi/cost.go` |
| `COST_INSTANCE_PRICES` | `cost.instancePrices` | `type=price,...`, e.g. `t3.medium=0.0416` | empty | Per instance-type hourly prices for node cost | `internal/httpapi/cost.go` |

## Security, dashboard and leader election

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `DASHBOARD_TOKEN` | `dashboard.token` (Secret) | any string; use `openssl rand -hex 32` | empty | Bearer token for every `/api/` route. Empty means `/api/` returns 503 | `internal/httpapi/http.go` |
| `TLS_CERT_CHECK` | `rbac.readTLSSecrets` | `true`, anything else is off | `false` | Runs the TLS certificate expiry check; the same value grants the secret-list RBAC it needs | `internal/kube/security.go` |
| `LEADER_LEASE_NAMESPACE` | `leaderElection.namespace` (empty: the agent's namespace) | namespace | `kube-system` when unset; the chart always sets it | Where the `auto-agent-leader` Lease lives; the chart's lease Role follows it | `cmd/auto-agent/run.go` |

## Admission webhook

`webhook.enabled` renders the webhook registration and Service, mounts the
serving certificate on the controllers and sets both certificate variables
(ISS-032, 2026-10-08). The certificate comes from cert-manager by default
(`webhook.tls.certManager`: a self-signed Issuer and a Certificate, CA
injected into the registration), or from an existing `kubernetes.io/tls`
Secret named by `webhook.tls.secretName` with its CA in `webhook.caBundle`.
The chart refuses to render with neither. The agent binds port 8443 before
it reports ready, fails its start when the certificate cannot be read, and
loads a renewed certificate without a restart.

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `WEBHOOK_CERT_FILE` | set by `webhook.enabled` | path to a mounted TLS certificate | empty (webhook off) | Server certificate | `cmd/auto-agent/run.go` |
| `WEBHOOK_KEY_FILE` | set by `webhook.enabled` | path to the matching key | empty (webhook off) | Server key | `cmd/auto-agent/run.go` |
| `WEBHOOK_REQUIRE_LIMITS` | `webhook.requireLimits` | `true`, `false` | on unless `false` | Reject workloads without resource limits | `cmd/auto-agent/run.go` |
| `WEBHOOK_REQUIRE_READINESS` | `webhook.requireReadiness` | `true`, `false` | on unless `false` | Reject workloads without readiness probes | `cmd/auto-agent/run.go` |
| `WEBHOOK_BLOCKED_IMAGES` | `webhook.blockedImages` | comma-separated list of images | empty | Reject workloads using these images | `cmd/auto-agent/run.go` |

## Escalation

Every critical finding, and every fix the API server refused, is sent to
each configured channel after Slack (ISS-080). Findings are deduplicated by
the same window as Slack; a refused fix pages once per workload and action
per window. Text is redacted first. Sending runs in the background with a
10 second timeout per channel and at most 4 in flight; beyond that an
escalation is dropped and counted in
`auto_agent_handler_errors_total{reason="escalation",action="dropped"}`, and
each failed channel is counted under its own name.

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `PAGERDUTY_ROUTING_KEY` | `escalation.pagerdutyRoutingKey` (Secret) | routing key | empty | Pages PagerDuty | `internal/escalation/escalation.go` |
| `OPSGENIE_API_KEY` | `escalation.opsgenieApiKey` (Secret) | API key | empty | Alerts OpsGenie | `internal/escalation/escalation.go` |
| `SMTP_HOST` | `escalation.smtpHost` | host | empty | Sends email | `internal/escalation/escalation.go` |
| `SMTP_PORT` | `escalation.smtpPort` | port | chart: `587` | SMTP port | `internal/escalation/escalation.go` |
| `SMTP_USER` | `escalation.smtpUser` | user | empty | SMTP user | `internal/escalation/escalation.go` |
| `SMTP_PASS` | `escalation.smtpPass` (Secret) | password | empty | SMTP password | `internal/escalation/escalation.go` |
| `SMTP_FROM` | `escalation.smtpFrom` | email | empty | Sender | `internal/escalation/escalation.go` |
| `ESCALATION_EMAIL_TO` | `escalation.emailTo` | email | empty | Recipient | `internal/escalation/escalation.go` |

## Learning mode

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `LEARNING_ENABLED` | `learning.enabled` | `true`, anything else is off | `false` | Collects per-workload CPU baselines (shown at `/api/baselines`). With 50 samples, a workload's learned high-water mark, clamped to 0.5 to 0.95, replaces `SCALE_CPU_THRESHOLD` for it (ISS-012) | `cmd/auto-agent/run.go` |
| `LEARNING_PERIOD_DAYS` | `learning.periodDays` | positive integer | `14` | How long baselines are learned for | `cmd/auto-agent/run.go` |

## Config reload (PLAN-002 Part A)

When a ConfigMap changes, the controller restarts the workloads that use the
changed keys, one at a time, through the mutation gate; see GUIDE section
"Config reload". It follows the mode (dry-run only records) and acts only in
the fix scope. Argo Rollouts are covered when their CRD is installed: the
controller checks at startup, and the chart grants `get`, `list` and
`patch` on `argoproj.io/rollouts` (PLAN-002 A4).

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `RELOAD_ENABLED` | `reload.enabled` | `true`, `false` | `true` | Watch ConfigMaps in the watch scope and reload the workloads that use changed keys | `internal/kube/reload.go` |
| `RELOAD_SECRETS` | `reload.secrets` | `true`, `false` | `false` | **Also Secrets.** Off by default: it adds Secret list and watch inside the fix ceiling. Only key names and SHA-256 prefixes are kept; values are never logged. See GUIDE "Reloading on Secret changes" | `internal/kube/reload_watch.go` |
| `RELOAD_ON` | `reload.reloadOn` | `auto`, `always` | `auto` | `auto` restarts only when a running pod cannot see the change (env, envFrom, subPath mounts); a plain volume mount is updated in place and skipped. `always` restarts on every used key. Per workload: annotation `auto-agent.io/reload-on` | `internal/kube/reload_policy.go` |
| `RELOAD_DEBOUNCE` | `reload.debounce` | Go duration | `10s` | Edits to one object within this window give one reload | `internal/kube/reload.go` |

## Network probes (PLAN-002 phase 14)

Every node agent runs these from its own pod network, so a node that
resolves nothing or cannot reach a ClusterIP is found even when every pod
reports Ready. They only resolve names and open TCP connections. A probe is
reported after two failures in a row, once per run of failures.

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `NET_PROBE_INTERVAL` | `probes.interval` | Go duration | `1m` | How often each node probes | `internal/kube/netprobe.go` |
| `DNS_PROBE_ENABLED` | `probes.dns` | `true`, `false` | `true` | Resolve `kubernetes.default.svc.<domain>`: DNSResolutionFailed, DNSSlow (over 1s) | `internal/kube/netprobe.go` |
| `DNS_CLUSTER_DOMAIN` | `probes.clusterDomain` | domain | `cluster.local` | The cluster's DNS domain | `internal/kube/netprobe.go` |
| `DNS_PROBE_EXTERNAL` | `probes.dnsExternalName` | host name | empty (off) | Also resolve this name, to test the upstream resolvers (R0 when it fails) | `internal/kube/netprobe.go` |
| `SERVICE_PROBE_ENABLED` | `probes.services` | `true`, `false` | `false` | Dial up to 20 Services with ready endpoints per pass: ServiceUnreachable points at kube-proxy or the CNI on that node | `internal/kube/netprobe.go` |
| `EGRESS_PROBE_TARGET` | `probes.egressTarget` | `host:port` | empty (off) | Dial this address: EgressBlocked | `internal/kube/netprobe.go` |

## Tracing

OpenTelemetry spans for every reported finding (`finding <Reason>`) and
every gate decision (`gate <action>`, with its outcome), exported over
OTLP/HTTP (ISS-018). Attributes are names only: reason, namespace,
workload, rung, severity, action and outcome; no message text.

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `TRACING_ENABLED` | `tracing.enabled` | `true`, `false` | `false` | Export spans; the agent will not start with it on and no endpoint | `internal/tracing/tracing.go` |
| `TRACING_ENDPOINT` | `tracing.endpoint` | OTLP/HTTP URL | empty | Where spans go | `internal/tracing/tracing.go` |

## Approvals (rung R3, PLAN-002 phase 15)

Some findings carry the exact change that fixes them. In fix mode, inside
the fix scope, that change waits in a queue on the leader until a listed
Slack user presses Approve on the signed callback. It then goes through the
mutation gate, which checks mode, scope, guardrails and the rate limiter
again. An approval is applied once; a second press is refused. The audit
log records who approved. The dashboard Approvals tab lists the queue and
can reject, never approve. The queue is in memory: a restart or a change of
leader drops what is pending (ISS-078).

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `APPROVAL_TTL` | `approvals.ttl` | Go duration | `30m` | A queued change expires after this | `internal/kube/approvals.go` |
| `APPROVAL_GROUPS` | `approvals.groups` | comma separated `slack:<user id>` | empty (off) | Who may approve; empty turns approvals off | `internal/kube/approvals.go` |

## Roles (ADR-001)

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `KUBE_API_QPS` | `agent.apiQps` | positive integer | `50` | Kubernetes API requests per second each pod may send (client-side limit). Lower it on large clusters with many nodes | `cmd/auto-agent/main.go` |
| `KUBE_API_BURST` | `agent.apiBurst` | positive integer | `100` | Short bursts above `KUBE_API_QPS` | `cmd/auto-agent/main.go` |
| `AGENT_ROLE` | set per workload by the chart | `all`, `node`, `controller` | `all` | `node`: watches its own node, forwards events, serves only probes and metrics. `controller`: cluster loops, the event log, dashboard and API. `all`: both in one process, for local runs. Anything else stops the agent at start | `cmd/auto-agent/run.go` |
| `NODE_REMEDIATION` | `agent.nodeRemediation` | boolean | false | Opt in to node cordon, uncordon and pod eviction under pressure. Node scheduling affects every namespace. Requires a Helm upgrade for RBAC. | `internal/kube/nodes.go` |
| `CONTROLLER_URL` | set by the chart | URL of the controller Service | empty | Where a node agent sends its events; required for `node` | `cmd/auto-agent/run.go` |
| `INTERNAL_TOKEN` | generated by the chart (Secret) | any string; use `openssl rand -hex 32` | empty | Authenticates node agents to the controller's event ingest; required for `node`, and the controller refuses forwarded events without it | `cmd/auto-agent/run.go`, `internal/httpapi/ingest.go` |

## Set by Kubernetes (downward API)

The chart sets these from the pod itself. Do not override them.

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `NODE_NAME` | none (`spec.nodeName`) | node name | empty | The pod informer and node actions cover only this node; empty disables node actions | `cmd/auto-agent/run.go`, `internal/kube/watcher.go` |
| `POD_NAME` | none (`metadata.name`) | pod name | empty | Leader election identity, dashboard top bar | `cmd/auto-agent/run.go`, `internal/leader/leader.go` |
| `POD_NAMESPACE` | none (`metadata.namespace`) | namespace | empty | Namespace of the ConfigMap that is hot reloaded | `cmd/auto-agent/run.go` |

---

## Image mirror (rewrites pods)

> **Warning: with `images.mirror.enabled` the admission webhook changes
> pods as they are created.** An image whose normalized reference starts
> with an allowlist entry is rewritten to the prefix plus that reference:
> `nginx:1.25`, which is `docker.io/library/nginx:1.25`, becomes
> `registry.internal/docker.io/library/nginx:1.25`. It needs
> `webhook.enabled` and a non-empty allowlist (the chart and the agent both
> refuse otherwise), never rewrites an image already under the prefix,
> leaves the agent's own and the system namespaces alone, never denies a
> pod (`failurePolicy: Ignore`), and the agent warns at startup (ISS-012).

| Variable | Helm value | Allowed values | Default | Effect | Read in |
| --- | --- | --- | --- | --- | --- |
| `IMAGE_MIRROR_ENABLED` | `images.mirror.enabled` | `true`, `false` | `false` | Turn the rewrite on | `cmd/auto-agent/run.go` (`imageMirror`) |
| `IMAGE_MIRROR_PREFIX` | `images.mirror.prefix` | registry path ending in `/` | chart: `registry.internal/` | Prepended to the normalized reference | `internal/webhook/mirror.go` |
| `IMAGE_MIRROR_ALLOWLIST` | `images.mirror.allowList` | comma separated prefixes of normalized references | empty | Only these images are rewritten, e.g. `docker.io/library/,quay.io/prometheus/` | `internal/webhook/mirror.go` |

Every key the chart sets is read by the agent; `TestConfigReference_MatchesCodeAndChart`
keeps it that way (`anomalies.pollInterval` was removed in phase 17: the
scale loop drives anomaly checks).

## Chart values that shape the deployment

These do not become variables; they change what the chart renders.

| Helm value | Default | Effect |
| --- | --- | --- |
| `image.digest` | empty | Pins the image as `repository@digest`; `image.tag` is then ignored (CLAUDE.md constraint 11). Set it in production |
| `image.repository`, `image.tag`, `image.pullPolicy` | `ghcr.io/supersaiyane/auto-agent-k8s`, `1.0.0`, `IfNotPresent` | Agent image |
| `namespace` | empty: the release namespace (`helm -n auto-agent`) | Namespace the agent, ConfigMap and Secret live in; never watched |
| `priorityClassName` | `system-node-critical` | Keeps the agent scheduled under node pressure |
| `initImage` | `busybox:1.36` pinned by digest | Init container that chowns the log directory |
| `tolerations` | tolerate everything | Node agents run on every node, control plane included |
| `controller.replicas` | `2` | Controller Deployment replicas (ADR-001); one leads, the other proxies to it |
| `controller.tolerations` | `[]` | Tolerations for the controllers only; node agents use `tolerations` |
| `controller.resources` | requests 50m / 128Mi, limits 500m / 512Mi | Controller container resources |
| `internalToken` | empty: generated once, kept across upgrades | Sets `INTERNAL_TOKEN` in the Secret |
| `resources` | requests 50m / 128Mi, limits 300m / 384Mi | Node agent container resources |
| `env` | `[]` | Extra environment variables; win over the ConfigMap |
| `logs.efs.path` | `/var/log/auto-agent` | Host directory mounted at `/var/log/auto-agent` |
| `networkPolicy.enabled` | `true` | Render the NetworkPolicy |
| `networkPolicy.allowFromNamespaces` | `["monitoring"]` | Namespaces allowed to reach port 8080 |
| `rbac.readTLSSecrets` | `false` | Also grants secret list in the fix ceiling namespaces, which is where the check reads (see `TLS_CERT_CHECK`) |
| `reload.*` | see the Config reload section | Also grants patch on StatefulSets, DaemonSets and CronJobs in the write Roles, ConfigMap list and watch in the controller's read role, and with `reload.secrets` Secret list and watch inside the fix ceiling |
| `rbac.fixAnywhere` | `false` | One write ClusterRole instead of a Role per ceiling namespace (see `FIX_ANYWHERE`) |
| `webhook.enabled` | `false` | Render the webhook registration and Service |
| `webhook.failurePolicy` | `Ignore` | `Ignore` or `Fail` when the webhook is unreachable |
| `webhook.tls.certManager` | `true` | Ask cert-manager for the serving certificate (needs cert-manager installed) |
| `webhook.tls.secretName` | empty | Use this existing TLS Secret instead; set `webhook.caBundle` with it |
| `webhook.caBundle` | empty | Base64 CA bundle for the webhook registration; only with `webhook.tls.secretName` |
