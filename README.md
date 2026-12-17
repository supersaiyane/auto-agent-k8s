# auto-agent-k8s

[![CI](https://github.com/supersaiyane/auto-agent-k8s/actions/workflows/ci.yaml/badge.svg?branch=master)](https://github.com/supersaiyane/auto-agent-k8s/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/supersaiyane/auto-agent-k8s?sort=semver&label=release&color=blueviolet)](https://github.com/supersaiyane/auto-agent-k8s/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-yellow.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Kubernetes](https://img.shields.io/badge/kubernetes-agent-326CE5?logo=kubernetes&logoColor=white)](docs/GUIDE.md)
[![Helm](https://img.shields.io/badge/helm%20chart-1.2.0-0F1689?logo=helm&logoColor=white)](charts/auto-agent)
[![Coverage](https://img.shields.io/badge/coverage-95%25-brightgreen)](scripts/coverage-check.sh)
[![Mutation tested](https://img.shields.io/badge/mutation%20tested-gremlins-orange)](Makefile)
[![Default mode](https://img.shields.io/badge/default%20mode-dry--run-informational)](docs/CONFIGURATION.md)

auto-agent-k8s watches Kubernetes workloads and nodes, gathers evidence when
they fail, and suggests or applies a fix. For example, it can restart a
crashing pod, roll back a stalled deployment or reload workloads after a
configuration change.

**Start in dry-run.** The agent records proposed repairs without changing
workloads or nodes. It still maintains its leader lease and can write its
own settings and approval records. The default fix scope is empty.

**Proposed capability on hold.** [Autonomous Security & Resilience Framework
(ASRF)](docs/plans/PLAN-009-asrf.md) would detect suspicious automation
and stop tasks that stray from an authorized objective. See
[Upcoming features](#upcoming-features) for scope and availability.

## Release v1.2.0

Use the [release assets](https://github.com/supersaiyane/auto-agent-k8s/releases/tag/v1.2.0)
and [verification and rollback guide](docs/releases/v1.2.0.md). The published
image targets Linux AMD64. Keep dry-run enabled and the repair scope empty.
Staging and production rollout are [on hold](#upcoming-features).

> **Upgrading from v1.0.x?** Use the digest-pinned chart archive.
> Upgrade both roles together and request fresh proposals for legacy approvals.
> [Check the upgrade steps](docs/GUIDE.md#45-upgrade-and-uninstall).

## Release history

| Date | Improvement | Evidence |
| --- | --- | --- |
| 2026-12-15 | Node remediation became opt-in. Policy checks wait for readiness and leader work stops on lease loss. | [PR #23](https://github.com/supersaiyane/auto-agent-k8s/pull/23) |
| 2026-12-15 | Shared hourly policy budgets survive leadership changes and Helm upgrades. Dry-run models repeated attempts locally. | [Budget design](docs/adr/ADR-004-policy-budgets.md) |
| 2026-12-15 | Approvals recheck target identity and current policy. A replacement CronJob was refused after failover. | [Live test](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596370300/job/152729774979) |
| 2026-12-15 | Watcher overflow triggers a cache rescan. Sustained synthetic updates and recovery were measured separately. | [Scale results and limits](tasks/STATUS.md#scale-validation) |
| 2026-12-15 | Both installation paths protect existing kind clusters. Raw deployment must pass before image publication. | [Verification](tasks/STATUS.md#remote-verification) |
| 2026-12-16 | Release checks wait for both rollouts and compare every ready agent with the signed digest. | [Clean installation](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49714416865) |
| 2026-12-16 | Versioned container, Helm archive, SBOM and checksums share a release. | [Package and staging instructions](docs/releases/v1.1.0.md) |
| 2026-12-17 | Reload readiness and handoff, approval audits, HPA ownership checks, redaction and direct queue timing | [v1.2.0 release notes](docs/releases/v1.2.0.md) |
| 2026-12-17 | Parallel local regression and isolated mixed workload checks | [Test commands and logs](docs/wiki/08-testing.md#one-command-for-local-tests) |

## What the agent can change

| Operation | Default | How to enable it |
| --- | --- | --- |
| Detect incidents and preview repairs | Dry-run | Select a test namespace for realistic workload previews |
| Repair workloads | Off | Set `agent.mode=fix` and include the namespace in the effective fix scope |
| Cordon or uncordon a node | Off | Also set `agent.nodeRemediation=true` through Helm. A cordon affects scheduling across namespaces |
| Evict pods under node pressure | Off | Enable node remediation. Evictions require a cordoned node and an eligible pod in the fix scope |

**Before unattended operation**, verify [shared policy budgets](docs/adr/ADR-004-policy-budgets.md)
with the matching chart and image. Local rate, breaker and blast radius
counters reset on restart.
The approval gate rechecks resource identity, current labels and action
preconditions. [Check the upgrade notes](docs/wiki/05-safety.md#reviewing-a-queued-fix)
before switching versions. Older pending items cannot prove identity.

## Start here

Everything is in **[docs/GUIDE.md](docs/GUIDE.md)**, the complete guide. Jump
to what you need:

| I want to... | Go to |
| --- | --- |
| Understand what this is (new to Kubernetes is fine) | [What it is](docs/GUIDE.md#1-what-it-is-in-plain-words), [Concepts](docs/GUIDE.md#2-concepts-you-need) |
| Try it on my laptop in 10 minutes | [Try it locally](docs/GUIDE.md#3-try-it-locally-in-10-minutes) |
| Deploy it to a real cluster | [Deploy](docs/GUIDE.md#4-deploy-to-a-real-cluster), [Configuration](docs/GUIDE.md#5-configuration) |
| Use the dashboard and the kubectl terminal | [Dashboard](docs/GUIDE.md#6-the-dashboard) |
| Call the API or scrape metrics | [HTTP API and metrics](docs/GUIDE.md#7-the-http-api) |
| Run it day to day (modes, pausing, per-workload policies) | [Day-2 operations](docs/GUIDE.md#8-day-2-operations) |
| Fix a problem with it | [Troubleshooting](docs/GUIDE.md#9-troubleshooting) |
| Review the design | [Architecture](docs/GUIDE.md#10-architecture), [Security model](docs/GUIDE.md#11-security-model), [ADR-001: node and controller roles](docs/adr/ADR-001-node-and-controller-roles.md), [ADR-002: watch and fix scope](docs/adr/ADR-002-watch-and-fix-scope.md), [ADR-003: durable approval queue](docs/adr/ADR-003-durable-approval-queue.md) |
| Look up any setting (every variable, its options and default) | [Configuration reference](docs/CONFIGURATION.md) |
| Change the code | [Developing](docs/GUIDE.md#12-developing), [CLAUDE.md](CLAUDE.md) |

### Quick start (kind)

```bash
kind create cluster
./deployment/deploy.sh                    # build, deploy, restart on the new image, print the dashboard address
./deployment/test-apps/deploy-apps.sh     # sample broken apps to watch it work
```

## How it works

It runs as two parts (ADR-001):

- a **node agent** (DaemonSet) on every node, which watches the pods on its
  own node and is the only one that acts on that node;
- a **controller** (Deployment, leader elected), which runs the cluster-wide
  checks, the dashboard and API, the approval queue and config reload.

The elected controller runs scheduled cluster checks using the lease
context. Losing the lease cancels those checks. Node agents keep watching
their own nodes independently.

`agent.watchNamespaces` selects workloads to monitor. `agent.fixNamespaces`
sets the initial workload fix scope. A saved dashboard selection takes
precedence within the RBAC ceiling. The node remediation switch is separate.

[The remediation gate](internal/kube/gate.go) checks scope, mode, policy
readiness, guardrails and available capacity before applying a fix.
[The safety guide](docs/wiki/05-safety.md) explains the exceptions and limits.

| Guarantee | Enforced by |
| --- | --- |
| Workload repairs pass through the gate | `TestMutationsOnlyThroughGate` (parses the source) |
| No repair outside `fix` or past a guardrail | `TestGate_NoMutationOutsideFixOrWhenBlocked` |
| No workload repair outside the fix scope | `TestGate_OutsideFixScopeOnlySuggests` |
| Node writes require opt-in and failed cordons stop eviction | `TestRBAC_NodeRemediationOptIn`, `TestNodePressure_DisabledOrCordonFailed` |
| Startup and lease loss block unsafe work | `TestGate_WaitsForInitialPolicies`, `TestGate_CancelledTerm` |
| Only the agent on a node acts on that node | `TestNodePressure_OnlyAgentOnThatNodeActs` |
| RBAC grants exactly what the code calls | `TestRBAC_ChartMatchesCode` (renders the chart) |
| Workload writes only through namespaced Roles | `TestRBAC_WritesAreNamespacedAndLeasePinned` |
| No client error silently dropped | `TestAPIErrorsAreNotSwallowed` |
| Dashboard API needs a token and reads only watched namespaces | `TestAPI_EveryRouteRequiresToken`, `TestAPI_NoRouteLeaksNonAllowlistedNamespaces`, `TestNodeFigures_ReadOnlyWatchedNamespaces` |
| No secret leaves the cluster in LLM, Slack, tickets, PRs or alerts | `TestOutboundClientsRedact` |

## Install with Helm

For a local trial, use the [kind quick start](#quick-start-kind). For a
shared cluster, prepare a private values file with a verified image digest,
a dashboard token and a test namespace. See the [installation guide](docs/GUIDE.md#4-deploy-to-a-real-cluster).

```bash
helm upgrade --install auto-agent charts/auto-agent -n auto-agent --create-namespace \
  -f my-values.yaml --set agent.mode=dry-run --set agent.nodeRemediation=false
kubectl -n auto-agent rollout status deployment/auto-agent-controller
kubectl -n auto-agent rollout status daemonset/auto-agent
```

Check `/api/status` and `/api/dry-run` with the dashboard token. Without a
token the API returns 503. Keep node remediation disabled during the pilot.

## Develop

Run [`./run.sh`](run.sh) from the repository root to choose a task by number.
Use `./run.sh --list` to browse or `./run.sh 1` for safety checks without Docker.
Run [all local automated tests](docs/wiki/08-testing.md#one-command-for-local-tests) with `./run.sh 51`. It runs independent suites in parallel and saves a log for each.
Run [option 52](docs/wiki/14-scaling-production.md#local-mixed-workload) separately for watcher queue timing and concurrent policy updates on a disposable cluster.
Use `./run.sh 41` for [offline reloader tests](docs/wiki/08-testing.md#reloader-checks) or `./run.sh 42` for the disposable kind suite. Choose `0` to quit. Cluster actions ask you to type the current Kubernetes context.

**Run local E2E before pushing** when Docker Desktop is reachable.
Use `docker info` to check access, then run `make e2e e2e-raw` from the
repository root. The Helm target includes the dashboard test. GitHub runs the safety suite and
both installation paths on the pushed revision and verifies the signed
artifact on a clean cluster after publication.

[PLAN-008](docs/plans/PLAN-008-e2e-safety.md) adds independent remediation
checks. Run `make test-safety` without Docker and `make e2e-safety` on kind.
To repeat a single live scenario, use `make e2e-safety CASE=policy`.
Run `./run.sh 43` for the separate scaling and audit export checks.

**Use disposable kind clusters only.** All E2E targets require a fresh
cluster name and use a temporary kubeconfig. Follow [isolated test clusters](docs/GUIDE.md#isolated-test-clusters)
before running them.

```bash
make tools      # pinned golangci-lint, govulncheck and gremlins into bin/tools
make verify     # build, vet, race tests, coverage gate, lint, govulncheck,
                # writing check, helm lint, generated manifests in sync
make e2e        # dashboard in headless Chrome, then a kind cluster: dry-run
                # leaves pods alone, API needs a token, scopes hold, non-root
make e2e-reloader  # all ten reload scenarios on disposable kind
make e2e-raw    # raw deployment, secret preservation and teardown on disposable kind
make mutation   # mutation testing of the gate, guardrails, approvals,
                # redaction and rate limiting
make lint-shell # shellcheck over the scripts (install it: brew install shellcheck)
```

Project rules (definition of done, constraints) are in [CLAUDE.md](CLAUDE.md).
How each body of work was built is in [docs/plans/](docs/plans/), progress is
in [tasks/STATUS.md](tasks/STATUS.md) and [the findings tracker](tasks/ISSUES.md) lists
open work, acceptance tests, fixed issues and decisions.

## Features

The feature inventory describes the source on `master`. Every detector has a test (`TestEveryDetectorHasATest` keeps it
that way). Code paths and tests for each row:
[docs/wiki/23-feature-status.md](docs/wiki/23-feature-status.md).

### Implementation status

| Capability | Status | Staging considerations |
| --- | --- | --- |
| Pod, workload, node, network and storage findings | Implemented | Some signals need Prometheus or metrics-server. |
| Node agents, controller election and durable event history | Tested on kind | Check recovery with your node count and resource limits. |
| Policy gate, shared reservations and scoped dry-run | Tested on kind | Policy budgets are shared. Local rate limits and previews reset on restart. |
| Workload restart, rollback, scaling, reload and cleanup | Implemented, writes disabled by default | Review proposed fixes before enabling selected namespaces. |
| Approval queue and Slack decisions | Failover and replay tested | Configure approvers and a signing secret. |
| Node cordon and pressure eviction | Opt-in | Leave disabled in the pilot. Cordon affects scheduling cluster-wide. |
| Dashboard, token authentication and read-only terminal | Implemented | Protect the shared token. Personal OIDC sign-in is deferred. |
| Alerts, ticketing, GitOps, log storage and LLM diagnosis | Configuration dependent | Test with non-production destinations and credentials. |
| Quota and LimitRange findings | Guided only | Operators decide whether to change capacity. |
| Deployment history and duplicate suppression | Implemented | Grouping different findings by common cause is deferred. |
| Helm, raw manifests, image signing and release checks | Automated | Use the versioned release chart for its pinned image digest. |

### Detection

| Area | What it detects | Notes |
| --- | --- | --- |
| Pods (per node, real time) | CrashLoopBackOff, OOMKilled, ImagePullBackOff / ErrImagePull, CreateContainerConfigError, init container failures, NotReady, Pending, restart storms, RunContainerError, ContainerCannotRun, InvalidImageName, ErrImageNeverPull, PostStartHookError | Pod informer on each node |
| Pod states (leader) | Stuck terminating, volume failures, probe failures, unschedulable, preemption, readiness gates | `CheckPodStates` |
| Workloads (leader) | Stuck rollouts, failed Jobs, missed CronJobs, deadline exceeded, StatefulSet stuck, DaemonSet missing pods, paused Deployments, ReplicaSet failures, HPA issues, services with no endpoints, pending PVCs, ephemeral storage full, Deployment best-practice scan | Interval: `JOB_INTERVAL` |
| Nodes | Memory, disk and PID pressure, network unavailable, cordoned and forgotten, clock skew, container runtime issues | Pressure handled only by the agent on that node |
| Network | Per-node DNS, Service and egress probes, sandbox and CNI failures, NetworkPolicy blocks, conntrack and CoreDNS (Prometheus), Ingress TLS secrets | `netprobe.go`, `netchecks.go` |
| Storage and cluster | Missing StorageClass, volume attachment issues, claims almost full, LoadBalancer pending, Ingress backend missing, quota exhaustion, LimitRange violations, webhooks blocking, RBAC denials, API server throttling, etcd health, deprecated APIs, TLS cert expiry | Prometheus checks need `PROMETHEUS_URL`; cert expiry needs `rbac.readTLSSecrets` |
| Anomalies and learning | CPU anomalies against learned baselines; a learned threshold replaces the global one for scale-up after 50 samples | `learning.go` (`scaleUpThreshold`) |

Incidents name the Deployment (`deployment/<name>`), not its ReplicaSet, so
one app keeps one name across rollouts.

### Remediation in fix mode

| Action | Triggered by |
| --- | --- |
| Delete pod (restart) | CrashLoopBackOff, ImagePullBackOff, init container failure, NotReady |
| Roll back Deployment | Stuck rollout (ProgressDeadlineExceeded) |
| Scale Deployment up / down | CPU above / below threshold (skipped if an HPA exists) |
| Cordon node, evict pods, uncordon | Requires node opt-in. Memory or disk pressure triggers cordoning. Eviction skips critical and StatefulSet pods |
| Expand a PVC | Claim almost full, only when the StorageClass allows it, after approval |
| Reload workloads | A referenced ConfigMap (or, opt in, Secret) changed; one workload at a time, rolled back on stall |
| Clean up evicted pods, delete old failed Jobs | Housekeeping, on its own budget so it never spends the fix budget |
| Open a GitHub / GitLab PR (or a live commit) to raise memory | OOMKilled |
| Verify the fix worked | After every action |

Risky actions (R3) wait for a named approver, who approves from Slack. The
queue is stored in the `auto-agent-approvals` ConfigMap, so a restart or a
leader change does not lose it (ADR-003).

### Safety

| Feature | Status |
| --- | --- |
| Modes: observe, suggest, dry-run, fix | Dry-run defaults to local simulations that model cumulative limits without reserving live capacity |
| Single gate for remediation | Working; enforced by a source-parsing test |
| Watch scope and fix scope (ADR-002) | Workload scope and dashboard selection. Node cordoning is cluster-scoped |
| Guardrails: quiet hours, blast radius, circuit breaker, CRD policies | Matched hourly policy limits share a ConfigMap. Cleanup has a separate local limiter |
| Rate limiters (fixes and housekeeping) | Working; fail closed if missing |
| Deduplication | Working |
| Dry-run log of simulated actions | Working; does not spend the real budget |
| One actor per node, leader-only cluster loops | Working |
| Conflict-safe writes | Approved patches carry the live resource version. Approved pod deletions require matching UID and version. |
| Policy and config hot reload | Working, including switching to dry-run |

### Security

| Feature | Status |
| --- | --- |
| Dashboard API bearer token | Working; 503 if no token is set |
| Slack callback signature check, named approvers | Working |
| Least-privilege RBAC, checked against the code | Workload writes use namespace Roles by default. Node patch and pressure eviction require opt-in |
| Forbidden API reads counted and logged | Working (`auto_agent_api_errors_total`) |
| Secret and PII redaction on everything sent out | Working: LLM, Slack, escalation, tickets, PRs, alerts, terminal output |
| NetworkPolicy | Working (allows `monitoring` by default) |
| Hardened container | Distroless, non-root, read-only root. Set `image.digest` to pin the deployed image |
| Admission webhook (limits, probes, blocked images; optional image mirror) | Working, off by default |

### Integrations

| Integration | Status |
| --- | --- |
| Slack alerts and approval buttons | Working |
| Alertmanager | Working |
| PagerDuty, OpsGenie, email | Working: critical findings and refused fixes |
| GitHub Issues / Jira tickets | Working |
| GitHub / GitLab PRs, or `gitops.mode: live` | Working (memory bump on OOM) |
| LLM diagnosis | Working, off by default (`llm.enabled`) |
| Prometheus / metrics-server CPU, Kubecost / OpenCost | Working |
| S3 / EFS log bundles, audit log | Working |

### Dashboard and API

| Feature | Status |
| --- | --- |
| Embedded web dashboard (events, fixes, cluster, nodes, resources, cost, dry run, approvals, reloads, compliance, baselines, settings) | Working |
| Read-only kubectl terminal (get, describe, logs, events, rollout status, auth can-i, agent why/gate/status) | Working; watched namespaces only, output redacted |
| Settings tab: change the fix scope inside the ceiling | Working; audited |
| `/metrics`, `/healthz`, `/readyz` | Working; readiness waits for informer sync |
| AutoRemediationPolicy CRD | Working; every field takes effect |

### Engineering and tooling

| Feature | Status |
| --- | --- |
| `make verify` | Working; fails on any lint or govulncheck finding |
| [v1.2.0 PR verification](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/50013896521) | Passed verification, Helm, raw YAML, safety, reloader and mutation jobs |
| [Master verification at ba5f142](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49601005644) | Passed race tests, lint, dependency scan, Helm checks, dashboard tests and kind end-to-end tests |
| Statement coverage in that run | Measured 95.1% excluding the HTTP test helper, 94.8% overall. The [coverage script](scripts/coverage-check.sh) enforces package and strict-function floors |
| Mutation testing in that run | All 198 measured mutations detected across the selected packages and functions |
| [Image workflow](.github/workflows/ci.yaml) | Eligible branch and tag pushes run a separate image job after verification, Helm, raw deployment, safety, reloader and mutation tests. Check its result for publication and signing |

## Upcoming features

**Backlog on hold as of 2026-12-17.** No delivery dates are assigned.
The [feature inventory](docs/wiki/23-feature-status.md) describes what is
available in v1.2.0. The [tracker](tasks/ISSUES.md) records the evidence
needed before work resumes.

| Proposed feature | Available now | On hold |
| --- | --- | --- |
| [Autonomous Security & Resilience Framework (ASRF)](docs/plans/PLAN-009-asrf.md) | Scope checks, policy budgets, approval checks and audit records | Proposed independent supervision, task budgets, decoy alerts and reversible containment. AI assistance would be optional. No ASRF functionality ships in v1.2.0. |
| [Incident grouping](docs/plans/PLAN-005-incident-grouping.md) | Deployment history and deduplication | Correlate related findings and coordinate notifications. |
| [Dashboard OIDC](docs/plans/PLAN-006-dashboard-oidc.md) | Shared bearer token | Individual sign-in, permissions and attribution. |
| [Quota increases](docs/plans/PLAN-007-quota-ceilings.md) | Guided quota advice | Automated changes with approved ceilings and ownership. |
| [Recurring tests](docs/plans/PLAN-008-e2e-safety.md#test-14-runner-budget-and-release-checks) | Local commands and change-triggered CI | TEST-14 remains undecided. No nightly safety or weekly load timer is enabled. |

The [reloader scenarios](tasks/ISSUES.md#reloader-e2e-tests) passed locally and in the [PR #26 reloader job](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/50013896521/job/154171548629).

### Validation and rollout on hold

| Area | Verified locally | Still required |
| --- | --- | --- |
| [Documentation](docs/wiki/20-contributing.md#first-time-reader-trial) | Script, YAML and Helm walkthroughs passed on disposable clusters. | DOC-06 needs an unaided first-time reader report. |
| [Staging](tasks/ISSUES.md#staging-and-rollout) | Local dry-run, fault recovery and mixed workload checks passed. | STG-01 through STG-03 need a designated AMD64 cluster, operator, signed digest, pilot and operational evidence. |
| Supervised repair | Fix paths tested on disposable fixtures. | STG-04 needs explicit approval, rollback criteria and storage driver validation. |

## Documentation

Full wiki: [docs/wiki/](docs/wiki/README.md), including
[configuration](docs/wiki/03-configuration.md),
[safety model](docs/wiki/05-safety.md),
[dashboard](docs/wiki/06-dashboard.md),
[security hardening](docs/wiki/15-security-hardening.md),
[troubleshooting](docs/wiki/11-troubleshooting.md) and the
[changelog](docs/wiki/19-changelog.md). See [changes since v1.0.0 and remaining work](tasks/STATUS.md).

## License

MIT
