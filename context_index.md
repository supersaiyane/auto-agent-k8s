# Context index

Exported symbols in `internal/kube` that other code depends on. Update on any
new or removed exported symbol (CLAUDE.md routing table). Started 2026-10-07.

| Symbol | File | Purpose |
| --- | --- | --- |
| `Deps` | `internal/kube/deps.go` | Shared dependencies for every handler and loop |
| `ComplianceFromEvents` | `internal/kube/compliance.go` | Compliance report computed from the event log; replaced the never-fed `ComplianceTracker` and `Deps.Compliance` (ISS-061) |
| `Deps.Recorder` | `internal/kube/deps.go` | An `events.Sink`: the `*events.Recorder` on the controller, an `*events.Forwarder` on node agents (ADR-001) |
| `Deps.Policies` | `internal/kube/deps.go` | Source of the current policy snapshot (hot reloader in production) |
| `Deps.Policy()` | `internal/kube/deps.go` | Current immutable policy snapshot; replaces the removed `Deps.Policy` field (ISS-007) |
| `Deps.NodeRemediation` | `internal/kube/deps.go` | Startup opt-in for node pressure actions, separate from workload fix scope. See `handleNodePressure` and chart RBAC. |
| `Deps.NodeName` | `internal/kube/deps.go` | Node this agent runs on; node actions only for this node (ISS-004) |
| `Deps.ScalingGates`, `Deps.TLSCertCheck`, `Deps.Endpoints`, `SelfCheckEndpoints` | `internal/kube/deps.go` | Settings that used to be read from the environment inside kube (PLAN-002 8.3) |
| `StartLogRetention(ctx, store, days)` | `internal/kube/retention.go` | Hourly log bundle cleanup; takes config instead of reading env |
| `PolicySource` | `internal/kube/deps.go` | Interface with `Get() *policy.Policy` |
| `EvaluateAndScale`, `CleanupEvictedPods`, `CheckFailedJobs`, `CheckStuckRollouts` | `internal/kube/scaler.go`, `workloads.go`, `jobs.go` | Leader-only loops called from `cmd/auto-agent/run.go` |
| `StartWatchers` | `internal/kube/watcher.go` | Pod and node informers; bounds concurrent handlers with `Deps` slots (no package semaphore, PLAN-002 9.4) |
| `Deps.HTTPClient` | `internal/kube/deps.go` | Injected client for self-check probes; nil means a default client (PLAN-002 9.1) |
| `CheckPodStates` | `internal/kube/podstate.go` | Leader pass over every watched pod: stuck terminating, volume failures, probes, unschedulable, preemption, readiness gates (PLAN-002 10.1 to 10.12); replaced `CheckVolumeAttachments` |
| `CheckStuckFinalizers`, `CheckDisruptionBudgets` | `internal/kube/lifecycle.go` | Leader checks: namespaces and claims held by finalizers (10.2), budgets blocking evictions (10.6) |
| `CheckResourcePressure`, `CheckControlPlane` | `internal/kube/promchecks.go` | Prometheus checks: CPU throttling, claims almost full (10.9, 10.10), etcd health, deprecated API use (10.13, 10.14); silent when `metrics.ErrNoPromQL` |
| `Rung`, `RungAlert` to `RungAuto` | `internal/kube/findings.go` | Fix ladder rung carried by every phase 10 finding; reported through the unexported `report()` |
| `Deps.Now` | `internal/kube/deps.go` | Injected clock for detector time windows; nil means time.Now |
| `NewDryRunLog`, `SimulateAction` | `internal/kube/dryrun.go` | Dry-run record of what the gate would have done |
| `NewReloader`, `Reloader.WatchConfig`, `Reloader.Records`, `ReloadRecord`, `ReloadOutcome` | `internal/kube/reload.go`, `reload_watch.go` | Config reload (PLAN-002 Part A): watch ConfigMaps (and Secrets when enabled), restart the workloads that use changed keys one at a time through the gate; the record behind `/api/reloads` |
| `StartNetworkProbes`, `CheckSandboxFailures`, `CheckSystemNetworkPods`, `CheckNetworkPolicyBlocks`, `CheckConntrack`, `CheckCoreDNS` | `internal/kube/netprobe.go`, `netchecks.go` | Network checks (PLAN-002 phase 14): probes from each node agent, and leader checks |
| `Approvals`, `NewApprovals`, `ApproveFix`, `RejectFix`, `ListApprovals`, `ApprovalView`, `Deps.Approvals`, `ErrApprovalsOff`, `ErrApprovalUnknown`, `ErrApprovalDecided`, `ErrApprovalStale`, `ErrNotApprover` | `internal/kube/approvals.go`, `approval_identity.go` | R3 approval queue (PLAN-002 phase 15): a finding's exact change waits for a listed approver, then goes once through `applyMutation`; wired to Slack and `/api/approvals` by `cmd/auto-agent/approvals.go` |
| `Approvals.StoreIn(kc, ns)`, `ApprovalsConfigMap` | `internal/kube/approval_store.go` | Durable queue (ADR-003, ISS-078): stored in the `auto-agent-approvals` ConfigMap, read and written per step with a resourceVersion precondition; controllers only (`newApprovalQueue` in `cmd/auto-agent/approvals.go`). Changes are stored as `fixSpec` and rebuilt by `buildFix` (`approval_fixes.go`) |
| `PolicyBudget`, `NewPolicyBudget(client, ns)`, `Deps.PolicyBudget`, `Deps.TicketerFor` | `internal/kube/budget.go`, `policycheck.go`, `deps.go` | AutoRemediationPolicy limits (ISS-037): hourly action budget per policy for `safety.maxActionsPerHour` (nil refuses, fail closed); per-policy ticketer for `escalation.ticketing` |
| `SimulateAction` | `internal/kube/dryrun.go` | Dry-run record; takes the pod labels since 2026-10-08 so it sees the same policy refusals as the gate (ISS-081) |
| `GatePreview`, `GateCheck` | `internal/kube/gate_preview.go` | The terminal's `agent gate`: each guardrail's answer for a namespace, from read-only calls only, so nothing is spent (PLAN-003 3.3) |
| `DeployTracker.RecordDeployAt` | `internal/kube/correlation.go` | Records a rollout at its real time; `ScanDeployments` dates revisions by rollout, not by when the agent saw them (ISS-076) |
| `SaveFixScope(ctx, deps, ns, names, from)`, `ErrOutsideCeiling` | `internal/kube/scope_settings.go` | Writes the dashboard's fix scope choice to the `auto-agent-scope` ConfigMap; refuses namespaces outside the ceiling; audits every attempt (ADR-002) |

Unexported but central: `applyMutation` (`internal/kube/gate.go`), the only
path that changes workloads; `tryFixAction` (`handlers.go`), its wrapper for
remediations that need recovery verification; and `writeAgentSetting`
(`scope_settings.go`), the only path that writes the agent's own ConfigMaps,
`auto-agent-scope`, `auto-agent-approvals` and `auto-agent-budgets`. `watchedNamespaces` (`namespaces.go`) lists the watch scope.
