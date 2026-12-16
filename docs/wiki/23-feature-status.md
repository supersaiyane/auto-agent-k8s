# Feature Status: What's Running vs What Needs Configuration

These entries describe the source in this checkout. Check the
[chart and image revision](../GUIDE.md#45-upgrade-and-uninstall) and
[findings and fixes](../../tasks/ISSUES.md) before enabling fixes.

See the [v1.1.0 status table](../../README.md#implementation-status) and
[staging criteria](../releases/v1.1.0.md). Incident grouping, OIDC and
quota increases are [deferred](../plans/README.md#deferred-work).

## Find a feature by symptom

Use your browser's Find command for the reason shown in **Events**, for
example `ImagePullBackOff`. Start with the affected namespace, workload and
time. The [reason tables](04-detection.md) describe the signals. Use the
[runbooks](12-runbooks.md) for investigation and [configuration reference](../CONFIGURATION.md)
for defaults, ranges and restart requirements.

**Release boundary.** The operational paths below target v1.1.0. The
numbered menu and [standalone safety tests](../plans/PLAN-008-e2e-safety.md)
require a newer source checkout. The new reloader tests and approval audit
changes await live verification. [Incident grouping, personal login and
automatic quota increases](../plans/README.md#deferred-work) are proposals.

### Diagnose an incident

Checks run automatically for watched resources when their inputs are
available. Keep the chart's read permissions for both roles. A missing
metric, expired Event or forbidden read leaves a gap. Inspect the agent
logs and metric source before interpreting an empty result. The chart
defaults to dry-run and an empty repair scope. Selecting a namespace on the
dashboard filters what you see. It does not grant write permissions.

| Symptom and reference | Inspect first | When to stop or escalate | Source checks |
| --- | --- | --- | --- |
| [Pod failing, pending or terminating](04-detection.md#pod-level-issues) | Pod status, previous container logs, probe errors, attached volumes and scheduling Events. Node watchers report crashes immediately on an update. | Fix a bad image or configuration before retrying. Leave force deletion to the owner. | Pod informer, `CheckPodStates`, `CheckDeadlineExceeded`, `CheckEphemeralStorageFull` |
| [Node unhealthy](04-detection.md#node-level-issues) | Node conditions, taints, resource pressure and maintenance records. | Coordinate with the node owner before changing scheduling. Eviction can disrupt unrelated workloads. | `CheckNodeHealth`, `CheckNodeExtended` |
| [Rollout or replica count stuck](04-detection.md#workload-level-issues) | Compare desired, updated and available replicas. Check pause state, admission messages and the previous revision. | Check migration compatibility before rollback. Never resume an intentional pause without approval. | `CheckStuckRollouts`, `CheckDeploymentPaused`, `CheckReplicaSetFailure`, `CheckStatefulSetStuck`, `CheckDaemonSetMissing` |
| [Job missed or failed](04-detection.md#workload-level-issues) | Read Job conditions and CronJob history. Look for a missed schedule or deadline. | A rerun can duplicate business work. Confirm idempotency first. | `CheckFailedJobs`, `CheckCronJobMissed` |
| [Capacity or scaling](04-detection.md#workload-level-issues) | Inspect HPA conditions, namespace quota, CPU throttling and free volume space. Pressure metrics need Prometheus. | Keep the HPA in control. Confirm policy limits and storage expansion support. Quota changes remain manual. | `CheckHPAIssues`, `CheckResourceQuotas`, `CheckResourcePressure` |
| [Storage or deletion stalled](04-detection.md#storage-issues) | Compare claim, StorageClass, attachments, zone and finalizers. | Ask the storage owner before resizing, removing finalizers or deleting a claim. | `CheckPendingPVCs`, `CheckStorageIssues`, `CheckStuckFinalizers` |
| [Service unreachable](04-detection.md#networking-issues) | Check labels, endpoints, ports, Ingress backends and NetworkPolicy. | Confirm connectivity from the affected pod. A policy warning alone cannot prove packet loss. | `CheckServiceEndpoints`, `CheckNetworkIssues`, `CheckNetworkPolicyBlocks` |
| [Pod networking or DNS](../GUIDE.md#89-network-checks) | Check sandbox events and CNI pods. CoreDNS latency and connection tracking need Prometheus. | Avoid broad firewall changes. Compare different nodes and approved probe targets. | `CheckSandboxFailures`, `CheckSystemNetworkPods`, `CheckConntrack`, `CheckCoreDNS` |
| [Admission, access or TLS](04-detection.md#security-and-configuration) | Look for rejected requests and affected service accounts. Certificate inspection needs explicit Secret access. | Ask the policy owner. Avoid granting cluster admin to silence a denial. | `CheckSecurityIssues`, `CheckWebhookBlocking`, `CheckRBACDenied` |
| [Eviction denied](05-safety.md#node-safety) | Inspect disruption budgets and replica readiness. | Restore capacity before attempting voluntary disruption. | `CheckDisruptionBudgets` |
| [Control plane warnings](../CONFIGURATION.md#metrics-source) | Check Prometheus coverage of etcd and API server metrics. | Escalate to the provider if managed control plane metrics are unavailable. | `CheckControlPlane` |
| [Custom anomaly](17-crd-reference.md) | Check the policy selector, PromQL result and threshold against known healthy traffic. | No matching policy or missing samples cannot establish healthy behavior. | `CheckAnomalies` |

### Choose an operator tool

| Goal | Where to look and what to use | Defaults and limits |
| --- | --- | --- |
| Follow an incident over time | [Dashboard tabs](../GUIDE.md#62-tabs) for Events, Deploys, Kubernetes events, Fixes, Charts and Report | A shared token controls access. Check retention and controller history before drawing conclusions from gaps. Deduplication can suppress repeats. |
| Investigate from the browser | [Terminal](../GUIDE.md#63-the-terminal-tab) and [API](16-api-reference.md) | Read-only command list and watch scope apply. Use a separate approved workflow for changes. |
| Control repairs | [Settings](../GUIDE.md#64-the-settings-tab-where-the-agent-may-fix), [gate and budgets](05-safety.md), [per-workload policy](../GUIDE.md#85-per-workload-policies-crd) | Check Audit and Dry run before enabling writes. Settings cannot grant missing RBAC. Rate and breaker state can reset on restart. |
| Review sensitive changes | [Approvals](05-safety.md#reviewing-a-queued-fix) | Disabled without approvers. Verify current target and impact. Dashboard allows rejection, Slack authorizes approval. |
| Pick up new configuration | [Reloads](../GUIDE.md#87-config-reload) and [Secret opt-in](../GUIDE.md#88-reloading-on-secret-changes) | ConfigMap reload is enabled. Secret watching is off. Plain mounted files can update in place. Argo Rollouts require the CRD at startup. |
| Understand spending | [Cost and Resources](13-cost-optimization.md) | Estimates use configured prices or provider APIs. Compare with billing before acting. |
| Route alerts and collect evidence | [Integrations](07-integrations.md), [metrics](18-metrics-alerting.md) and [log retention](../CONFIGURATION.md#logs-audit-and-retention) | External destinations need configuration and authorization. Test with synthetic data. An alert or ticket may leave the cluster even in dry-run. |
| Check resilience | [Architecture](10-architecture.md), [testing](08-testing.md) and [scaling](14-scaling-production.md) | Leader election coordinates scheduled work. Watcher rescans recover current state. Test your own workload density and failure modes. |

## Capabilities and prerequisites

| Feature | Proof | Notes |
|---------|-------|-------|
| **Watcher overload** | Coalesced cache rescan on saturation. See `internal/kube/watch_queue.go` and `TestWatcherOverflowReconcilesLatestOnce`. | [Synthetic status and failover results](../../tasks/STATUS.md#scale-validation). Application capacity depends on the workload. |
| **Dry-run limits** | Per-agent cumulative simulation reads live reservations without spending them. See `internal/kube/simulation.go` and `TestSimulationMatchesLiveSequence`. | No shared simulated counters across nodes |
| **Issue detectors** | Pod handlers in `internal/kube/watcher.go`; leader checks listed in `leaderChecks` (`cmd/auto-agent/run.go`); each audited and tested in `internal/kube/*_audit_test.go` (PLAN-002 phase 12); `TestEveryDetectorHasATest`, `TestEveryLeaderCheckHasATest` | Pod, node, workload, storage, network and security checks, each with its fix-ladder rung |
| **Pod deletion (fix mode)** | `tryFixAction: SUCCESS` in agent logs | Deletes crashing pods, controller recreates them |
| **Fix verification** | A fix counts only when the Deployment has fully rolled out (spec observed, every replica updated and ready) and stays healthy for a minute; a failed read is counted (ISS-038). Code: `internal/kube/fixtracker.go`. Tests: `TestAudit_VerifyFixes`, `TestDeploymentRecovered`, `TestVerifyFixes_FlappingAndReadErrors` | Not fixed after 15 minutes |
| **Dashboard UI** | `internal/httpapi/ui/`; `make ui-test` opens every tab | Events, Audit, Dry run, Fixes, Compliance, Deploys, Baselines, K8s events, Charts, Report, Cluster, Nodes, Cost, Resources, Terminal, Settings |
| **Event persistence** | `internal/events/recorder.go` | History depends on volume retention and controller replication |
| **Dedup / rate limiter / circuit breaker** | Dedup skipped events visible in logs | Fix scope, dry-run, rate limiter, dedup, circuit breaker, blast radius, quiet hours, CRD approval |
| **Node pressure remediation** | `internal/kube/nodes.go` | Opt in with `agent.nodeRemediation`. A failed cordon stops eviction. |
| **Node-local pod informer** | Filtered by `NODE_NAME` env var | Each pod watches only its own node's pods |
| **Leader election** | Elected controller runs scheduled checks with a lease context | Lease `auto-agent-leader` in the agent's namespace |
| **Config hot-reload** | ConfigMap changes picked up every 30s | Mode supports live reload. Node remediation requires a Helm rollout |
| **Cost estimation** | Working with built-in instance prices | 40+ AWS/GCP/Azure instance types hardcoded |
| **Resource efficiency** | Pod overuse/underuse/no-limits analysis | Based on requests vs limits comparison |
| **kubectl terminal** (PLAN-003) | `internal/httpapi/terminal*.go`, one command table; `terminal_test.go`, `make ui-test` | Read-only: get (20 kinds), describe, logs, events, rollout status and history, auth can-i, agent scope/why/gate/status; writes, exec and secrets refused with the reason; outputs redacted |
| **Watch scope and fix scope** (ADR-002) | `internal/policy/scope.go`, gate check in `internal/kube/gate.go`; tests `internal/policy/scope_test.go`, `TestGate_OutsideFixScopeOnlySuggests`; kind e2e scope case in `scripts/e2e-kind.sh` | Watches every non-system namespace; acts only in the fix scope, inside the Helm ceiling; suggests elsewhere |
| **Settings tab** (fix scope from the dashboard) | `internal/httpapi/scope.go`, `internal/kube/scope_settings.go`, `internal/httpapi/ui/app.js` (`viewSettings`); tests `internal/httpapi/scope_test.go`, `TestSaveFixScope`, `make ui-test` | Changes stored in the `auto-agent-scope` ConfigMap, kept across Helm upgrades, audited |
| **Config reload** (PLAN-002 Part A) | `internal/kube/reload*.go`; tests `reload_refs_test.go`, `reload_test.go`, the gate driver "config reload"; kind e2e reload case | ConfigMaps by default, Secrets opt-in; key level; debounce; one workload at a time with rollback on stall; Stakater annotations; Reloads tab |
| **Network checks** (PLAN-002 phase 14) | `internal/kube/netprobe.go` (node probes), `netchecks.go` (leader); `netchecks_test.go` | Per-node DNS, Service and egress probes; sandbox/CNI failures; kube-proxy and CNI pods (when kube-system is watched); NetworkPolicy blocks; conntrack and CoreDNS (Prometheus); Ingress TLS secrets |
| **Namespace selector** | `internal/httpapi/ui/app.js` (`fillNamespaces`, `inNs`); `make ui-test` | Filters every tab; never changes what the agent does |
| **Audit log** | Actions logged to `audit.jsonl` | Persistent on hostPath volume |
| **CRD controller** | Watches AutoRemediationPolicy resources; every field takes effect (ISS-037): restartStuckPods, scale min, max, step and allowHPAOverride, cooldown, maxActionsPerHour, requireApproval, slackChannel, ticketing. Dry-run reads shared hourly reservations. The terminal lists namespace policies. Shared limits passed live contention and upgrade tests (ISS-113, `internal/kube/budget.go`, `TestBudgetLastSlotAcrossAgents`). Code: `internal/kube/policycheck.go`, `scaler.go` (`scaleLimitsFor`), `handlers.go` (`postIncident`, `createTicket`). Tests: `TestPolicyRefusal_GateAndDryRun`, `TestEvaluateAndScale_PolicyStepMinAndHPAOverride`, `TestEvaluateAndScale_PolicyCooldown`, `TestPolicySlackChannelAndTicketing` | Policies loaded into in-memory cache |
| **Admission webhook** | Validates limits, probes and blocked images over TLS; the chart provides the certificate (cert-manager or a Secret), the agent reloads it on renewal (ISS-032). Code: `internal/webhook/validator.go`, `charts/auto-agent/templates/webhook.yaml`. Tests: `TestValidate`, `TestStart_ServesAndReloadsCertificate`, `TestStart_FailsClosed`; `make e2e` denies a Deployment without limits | Set `webhook.enabled` |

## Added in PLAN-002 phase 10 (2026-10-08)

Each runs on the leader, reports through one path that records its rung on
the fix ladder (R0 alert, R1 guided fix, R3 approve to fix), and is tested
with a bad case and a healthy control.
Prometheus rows need `METRICS_PROVIDER=prometheus` and stay silent without it.

| Detector | Reasons reported | Rung | Code | Test |
| --- | --- | --- | --- | --- |
| Pods stuck terminating | `PodStuckTerminating` | R1 (force delete stays with a person: a StatefulSet pod on a node that is not really down could run twice) | `internal/kube/podstate.go` | `TestStuckTerminating` |
| Volumes that do not attach or mount | `VolumeAttachFailed`, `VolumeMountFailed` | R1 | `internal/kube/podstate.go` | `TestVolumeFailures` |
| Probes failing before a crashloop | `LivenessProbeFailing`, `ReadinessProbeFailing`, `StartupProbeFailing` | R1 | `internal/kube/podstate.go` | `TestProbeFailures` |
| Why a pod cannot be scheduled (taint, affinity, resources, volume, topology spread) | `Unschedulable` | R1 | `internal/kube/podstate.go`, `scheduling.go` | `TestUnschedulable_ReportedByLeader`, `TestParseSchedulingFailure_OneCasePerCause` |
| Preemption, naming victim and preemptor | `Preempted` | R1 | `internal/kube/podstate.go` | `TestPreemption_NamesVictimAndPreemptor` |
| Readiness gates never met | `ReadinessGateUnmet` | R1 | `internal/kube/podstate.go` | `TestReadinessGates` |
| Namespaces and claims held by finalizers | `NamespaceStuckTerminating`, `PVCStuckTerminating` | R1 | `internal/kube/lifecycle.go` | `TestStuckFinalizers_NamespaceAndPVC` |
| Disruption budgets blocking evictions; refused evictions counted (`auto_agent_evictions_blocked_total`) | `PDBBlocksDisruption` | R1 | `internal/kube/lifecycle.go`, `nodes.go` | `TestDisruptionBudgets`, `TestNodePressure_EvictionRefusedByBudgetIsCounted` |
| Job hit its retry limit or deadline, reason in the alert | `JobFailed` | R1 | `internal/kube/jobs.go` | `TestFailedJob_ReasonInAlert` |
| HPA capped at its maximum for 15 minutes, higher maximum proposed within the policy ceiling | `HPAMaxedOut`, `HPAScalingFailed` | R1; R3 with approval | `internal/kube/workload_extended.go` | `TestHPA_StuckAtMaxOnlyWhenLimited` |
| Image pull cause: rate limit, unauthorized, not found, network; no retry where it cannot help | `ImagePullBackOff` | R1, or R4 for network | `internal/kube/handlers.go` | `TestImagePull_CauseDecidesRetry` |
| CPU throttling (Prometheus) | `CPUThrottled` | R1; R3 with approval | `internal/kube/promchecks.go` | `TestCPUThrottling` |
| Claims almost full; expansion offered only when the StorageClass allows it (Prometheus) | `VolumeAlmostFull` | R1; R3 with approval | `internal/kube/promchecks.go` | `TestVolumeAlmostFull` |
| etcd: no leader, leader churn, database near quota (Prometheus, self-managed control planes) | `EtcdNoLeader`, `EtcdLeaderChurn`, `EtcdDBNearQuota` | R0 | `internal/kube/promchecks.go` | `TestEtcdHealth` |
| Deprecated API use, with the replacement (Prometheus scraping the API server) | `DeprecatedAPIInUse` | R1 | `internal/kube/promchecks.go` | `TestDeprecatedAPIs` |

`TestEveryDetectorHasATest` (`internal/kube/detector_guard_test.go`) fails
when an exported `Check*` detector has no test. Its list of exceptions is
empty since PLAN-002 phase 12 (ISS-039) and must stay empty.

## Code Exists: Needs Configuration to Activate

### Messaging & Alerting

| Feature | What it does | How to activate | Without it |
|---------|-------------|-----------------|------------|
| **Slack** | Sends incident alerts with logs and LLM diagnosis. R3 approval requests carry Approve and Reject buttons (`internal/kube/approvals.go`); the callback endpoint verifies Slack signatures (`SLACK_SIGNING_SECRET`) and only a listed approver can approve (`internal/httpapi/slack_actions.go`) | Set `SLACK_WEBHOOK_URL` in secrets | Agent detects and fixes silently: visible only in dashboard |
| **Alertmanager** | Sends structured alerts (AutoAgentIncident, AutoAgentCircuitBreaker) | Set `ALERTMANAGER_URL` (e.g., `http://alertmanager:9093`) | No Alertmanager alerts fired: `FireIncident()` returns nil |
| **PagerDuty** | Triggers an incident for every critical finding and every fix the API server refused, after Slack, deduplicated, redacted, in the background with a 10s timeout (ISS-080). Code: `internal/kube/gate.go` (`escalate`, `escalateFailedFix`), `internal/escalation/escalation.go`. Test: `TestEscalation_CriticalFindingsAndFailedFixes` | Set `PAGERDUTY_ROUTING_KEY` in secrets | No pages |
| **OpsGenie** | Creates an alert for the same events as PagerDuty (ISS-080). Code and test as PagerDuty | Set `OPSGENIE_API_KEY` in secrets | No OG alerts |
| **Email** | Sends an email for the same events; SMTP bounded by a 10s timeout, STARTTLS when offered (ISS-080). Tests: `TestEmail_BoundedByContext`, `TestEveryChannelIsRedacted` | Set `SMTP_HOST`, `SMTP_FROM`, `ESCALATION_EMAIL_TO` | No emails |

### GitOps mode and image mirror

Both were unread chart values until ISS-012 was closed. `gitops.mode: live`
commits the OOM memory bump straight to the branch through the mutation gate
(`internal/kube/handlers.go`, `memoryBumpGitOps`). `images.mirror` rewrites
allowListed image references at admission (`internal/webhook/mirror.go`,
wired in `cmd/auto-agent/run.go`, `imageMirror`). Both are off by default and
warn at startup when on; see [CONFIGURATION.md](../CONFIGURATION.md).

### Ticketing & GitOps

| Feature | What it does | How to activate | Without it |
|---------|-------------|-----------------|------------|
| **GitHub PRs** | Opens PRs to bump memory on OOMKilled. With `gitops.valuesFile` it patches `<deployment>.resources.limits.memory` in that file when exactly one such key exists, else proposes a standalone patch file and says why; `gitops.author` sets the commit author (ISS-032, ISS-083). Code: `internal/kube/handlers.go` (`memoryBumpChange`), `gitops_content.go` (`PatchWorkloadMemory`), `internal/integrations/gitops.go`. Tests: `TestPatchWorkloadMemory`, `TestMemoryBumpChange`, `TestGitHubReadFileAndAuthor`, `TestGitLabReadFileAndAuthor` | Set `GIT_TOKEN`, `GITOPS_REPO` | OOM handler logs recommendation but doesn't open PR |
| **GitLab MRs** | Same as GitHub but for GitLab | Set `GIT_TOKEN`, `GITOPS_REPO`, `GITOPS_PROVIDER=gitlab` | No MRs opened |
| **GitHub Issues** | Creates/updates issues for incidents with dedup | Set `TICKETS_ENABLED=true`, `TICKETS_PROVIDER=github`, `GITHUB_TOKEN`, `GITHUB_REPO` | No tickets created |
| **Jira** | Creates Bug issues, adds ADF comments | Set `TICKETS_ENABLED=true`, `TICKETS_PROVIDER=jira`, `JIRA_TOKEN`, `JIRA_BASE_URL`, `JIRA_PROJECT_KEY`, `JIRA_EMAIL` | No Jira tickets |

### Intelligence & Metrics

| Feature | What it does | How to activate | Without it |
|---------|-------------|-----------------|------------|
| **LLM diagnosis** | Sends logs+events to LLM, gets SRE advice | Set `LLM_ENABLED=true`, `LLM_API_URL`, `LLM_API_KEY`, `LLM_MODEL` | No AI diagnosis: Slack messages won't have LLM section |
| **Learning mode** | Collects CPU baselines per workload (see `/api/baselines`). Once a workload has 50 samples, its learned high-water mark (mean plus two standard deviations), clamped to 0.5 to 0.95, is its scale-up threshold; the scaling event names which threshold was used (ISS-012). Code: `internal/kube/learning.go` (`scaleUpThreshold`). Tests: `TestScaleUpThreshold_Learned`, `TestEvaluateAndScale_UsesLearnedThreshold` | Set `LEARNING_ENABLED=true` + `METRICS_PROVIDER=prometheus` + `PROMETHEUS_URL` | Agent uses global static thresholds (SCALE_CPU_THRESHOLD) |
| **Auto-scaling** | Scales deployments based on CPU + gate signals | Set `METRICS_PROVIDER=prometheus`, `PROMETHEUS_URL` | No scaling: CPU queries return errors with metrics-server |
| **Anomaly detection** | Evaluates CRD PromQL rules | Set `PROMETHEUS_URL` + create AutoRemediationPolicy with anomalies | No anomaly detection: queries fail without Prometheus |

### Storage & Cost

| Feature | What it does | How to activate | Without it |
|---------|-------------|-----------------|------------|
| **S3 storage** | Persists incident logs to AWS S3 | Set `LOG_STORE=s3`, `LOG_S3_BUCKET`, `LOG_S3_PREFIX` + AWS credentials (IRSA) | Logs go to filesystem `/var/log/auto-agent/` on the node |
| **Kubecost** | Real cluster cost data from Kubecost API | Set `KUBECOST_URL` to Kubecost's API | Uses built-in instance-type price estimates |
| **OpenCost** | Real cluster cost data from OpenCost API | Set `OPENCOST_URL`; `deploy.sh --with-opencost` installs OpenCost | Same as above |

### Security

| Feature | What it does | How to activate | Without it |
|---------|-------------|-----------------|------------|
| **Admission webhook** | Validates deployments have limits, probes, non-blocked images | Set `webhook.enabled` (cert-manager, or `webhook.tls.secretName` and `webhook.caBundle`) | No admission validation: bad deployments are not prevented, only detected after the fact |
| **Fix anywhere** | One write ClusterRole instead of a Role per `fixCeiling` namespace, so the Settings tab can enable fixing in any non-system namespace | Set `rbac.fixAnywhere: true` | Writes are granted only by namespaced Roles in `fixCeiling` (the default) |

## Quick Activation Guide

### Supervised pilot

Use the [private Helm values example](../GUIDE.md#42-install-in-dry-run-always-start-here)
with a verified image digest and a test namespace. Confirm the effective
scope in Settings. Leave node actions disabled and review simulated
repairs before testing a workload fix.

Add [integrations](07-integrations.md) individually. Verify notification
delivery and review outbound data before enabling an external LLM.
Use the [configuration reference](../CONFIGURATION.md) for the keys and
defaults. Keep credentials outside version control.

## How to Verify an Integration is Working

| Integration | Verify command |
|-------------|---------------|
| Slack | Check agent logs: `grep "slack:" logs`: should show POST, not "no webhook" |
| Alertmanager | `curl http://alertmanager:9093/api/v2/alerts`: check for AutoAgentIncident |
| GitOps | Check GitHub/GitLab repo for branches named `auto-agent/oom-*` |
| Tickets | Search Jira/GitHub Issues for `[auto-agent]` in title |
| LLM | Check Slack messages for `_LLM diagnosis_:` section |
| Kubecost | Dashboard Cost tab shows `source: kubecost` instead of `default` |
| Learning | `curl -H "Authorization: Bearer $DASHBOARD_TOKEN" http://localhost:8080/api/baselines`: should show `learning: true` with baseline data |
| Prometheus | Agent logs should NOT show `metrics provider not implemented` |

## Added in PLAN-002 phase 15 (2026-10-08): approve to fix (R3)

| Feature | Status | Code | Test |
| --- | --- | --- | --- |
| Approval queue: holds the exact change, expires after `approvals.ttl` (30m), submitted at most once through the gate. Target identity, preconditions and live selectors rechecked (ISS-115); replays, expired and rejected items refused; the audit names the approver | Working; off until `approvals.groups` is set; fix mode and fix scope only; stored in the `auto-agent-approvals` ConfigMap, so it survives a restart and a leader change (ISS-078, ADR-003, 2026-10-12) | `internal/kube/approvals.go`, `approval_store.go` | `TestApprovalIdentityReplacementAfterRestart`, `TestApprovalPreconditions`, `TestApprovals_ApproveAppliesOnceAndRecordsApprover`, `TestApprovals_ExpiredAndRejectedAreRefused`, `TestApprovals_GuardrailsCheckedAgainAtApproval`, `TestApprovals_SurviveARestart`, `TestApprovals_TwoControllersShareOneQueue`, `TestApprovals_WriteAheadNeverAppliesTwice`, `TestApprovals_FailedStoreWriteAppliesNothing`; kind e2e approves on a new leader after the old one is deleted |
| Slack Approve and Reject buttons on the signed callback, listed users only | Working; needs `slack.signingSecret` and a Slack app with interactivity | `internal/httpapi/approvals.go`, `slack_actions.go` | `TestSlackActions_ApproveAndRejectNeedAListedApprover` |
| Dashboard Approvals tab and `/api/approvals` (list, reject; never approve) | Working | `internal/httpapi/approvals.go`, `ui/app.js` | `TestAPI_ApprovalsListFiltersAndRejects` |
| R3 changes: HPA maxReplicas, CPU limit (Deployment, StatefulSet, DaemonSet), claim expansion, Deployment resume, stuck DaemonSet pod delete, CronJob run now | Working behind approval | `internal/kube/approval_fixes.go` | `TestApprovalFixes_Changes`, `TestTemplateOwnerAndCPUPatch` |
| Stay at R1: stuck terminating pods (force delete), forgotten cordon (node patch), quota exhaustion (no ceiling defined, ISS-077), network pods down (kube-system), sandbox failures | By decision | `podstate.go`, `node_extended.go`, `quotas.go`, `netchecks.go` | their detector tests |

## Added in PLAN-002 phase 16 (2026-10-08): tracing and bounded metrics

| Feature | Status | Code | Test |
| --- | --- | --- | --- |
| OpenTelemetry spans for every finding and gate decision, OTLP/HTTP, names only | Working; off until `tracing.enabled` and `tracing.endpoint` (ISS-018) | `internal/tracing/tracing.go`, `internal/kube/findings.go`, `gate.go` | `TestSpan_Exported`, `TestTracing_FindingAndGateSpans` |
| Counters labelled by reason, type and namespace only; workload names stay on events and the audit log | Working (ISS-018) | `internal/obs/metrics.go` | `TestMetricLabelsAreBounded` |

## Added in PLAN-002 phase 17 (2026-10-11)

| Feature | Status | Code | Test |
| --- | --- | --- | --- |
| `gitops.mode: live`: the OOM memory bump is committed straight to the branch, no pull request; the commit passes the mutation gate and is audited as `gitops_commit`; startup warning | Working; off by default (`pr`) (ISS-012) | `internal/kube/handlers.go` (`memoryBumpGitOps`), `internal/integrations/gitops.go` (`Commit`) | `TestMemoryBumpGitOps`, `TestCommitToBaseBranch`, `TestLoad_GitOpsMode` |
| `images.mirror`: the admission webhook rewrites allowlisted image references to the mirror prefix as pods are created; never denies, skips the agent's and system namespaces; chart and agent refuse without `webhook.enabled` and an allowlist; startup warning | Working; off by default (ISS-012) | `internal/webhook/mirror.go`, `charts/auto-agent/templates/webhook.yaml`, `cmd/auto-agent/run.go` (`imageMirror`) | `TestMirror_Rewrite`, `TestServeMutate`, `TestImageMirror`; `make e2e` rewrites a pod's image |
| Argo Rollouts in config reload: listed through the dynamic client when the CRD is detected at startup, restarted through the gate, verified by `status.phase` (Paused for promotion is handed to Argo); `workloadRef` Rollouts restart through their Deployment | Working (PLAN-002 A4) | `internal/kube/reload_rollouts.go`, `reload.go` | `TestReload_ArgoRollouts`, `TestVerifyRollout_Phases`, `TestDetectRollouts` |
