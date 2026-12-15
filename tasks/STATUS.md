# Status

Updated 2026-12-15 against [master at d944363](https://github.com/supersaiyane/auto-agent-k8s/commit/d94436387dbc11cb409b6d55e290d724ff1099b6).

## Changes since v1.0.0

| Revision | What changed | Operator action |
| --- | --- | --- |
| [v1.0.1](https://github.com/supersaiyane/auto-agent-k8s/tree/v1.0.1) | MIT license and README badges | No remediation change |
| [PR #23](https://github.com/supersaiyane/auto-agent-k8s/pull/23) on master | Node remediation opt-in, conditional RBAC, policy readiness and precedence, scheduled check cancellation on lease loss | [Review the upgrade checklist](../docs/GUIDE.md#45-upgrade-and-uninstall). The chart still defaults to image `1.0.0`. |
| Same merge | Go 1.26.12, x/net v0.64.0 and digest-pinned builder. Image publication waits for mutation checks and uses the scanned build. | The [push workflow](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49545769920) passed. Match the chart to the deployed digest. |

## Validation

### Local changes after d944363

**Recheck on 2026-12-15.** No additional closures. The cluster protection
test passed again. Docker denied socket access during `docker info`, before
any registry lookup. Live cluster tests remain pending. [PR #25](https://github.com/supersaiyane/auto-agent-k8s/pull/25)
started remote validation. The [first run](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49595807445)
flagged the missing sentinel declaration for ISS-115. Registered
`ErrApprovalStale` alongside the other approval errors. The release job
now checks the image signature, installs the downloaded chart without
overrides and checks live controller and node image IDs (ISS-122). See [open work](ISSUES.md#open-work)
for the evidence needed to close each item.

On 2026-12-15 the stub test reproduced deletion of an existing cluster on
both original paths. After ISS-120, `sh scripts/test-e2e-cluster.sh` passed
with sh, dash and bash as the runner shell. It checks collisions, list and
creation failures, downstream errors, retention, changed identity and
cleanup on success or deletion failure. The workflow now requires raw E2E
before publication (ISS-121). A local YAML check confirmed the dependency.
Docker socket access was denied and ShellCheck was unavailable. Live runs
and Actions results for these changes remain pending.

### ISS-113 verification on 2026-12-15

Before the change, `TestBudgetLastSlotAcrossAgents` allowed a second write
during the first action and another after restart. The same scenario now
blocks both. [Budget tests](../internal/kube/budget_test.go) passed under
the race detector, including a conflict with a competing reservation.
The local Kubernetes package run measured 92.9% statement coverage with
network listener tests excluded. The new budget file and `applyMutation`
measured 100% statement coverage. Build, vet, differential lint and Helm
lint passed. The [kind test](../internal/kube/budget_kind_test.go) compiled.
Live kind, mutation testing and full CI remain pending. The published
baseline image below does not contain the shared budget.

### Safety and watcher regressions on 2026-12-15

| Finding | Observed locally | Evidence still needed |
| --- | --- | --- |
| ISS-115 | A replacement HPA was modified before the change. Revalidation now blocks it after a simulated restart. Both valid and stale cases passed for all supported fixes. Approval error mapping passed. | Real leader transition, replacement refusal and replay checks in Helm E2E |
| ISS-117 | The original preview let repeated repairs and cleanup exceed their separate limits. Replay against live gate decisions, a concurrent last slot and hourly expiry passed. | Cross-agent simulated attempts are outside the local model |
| ISS-118 | The previous full-pool test required dropping events. The replacement checks deferred work, retry counters, current state, cancellation and a single fake-client repair. | Sustained cluster measurement under ISS-119 |
| ISS-014 | Full package lint exposed pre-existing unchecked revision parsing and test setup. Malformed and negative revisions were accepted before the fix. The regression and unrestricted lint checks on kube and ratelimit passed afterwards. | No claim about unrelated packages |
| ISS-122 | The packaging script refused a malformed digest. A synthetic valid digest appeared in both packaged workloads. | A signed push and clean cluster install |

The final local race run measured 93.2% statement coverage for
`internal/kube`, 100.0% for `internal/ratelimit` and
100.0% for `internal/obs`. Listener-dependent tests were excluded
locally due to socket restrictions. Build, vet, differential lint, chart
lint and the stubbed cluster lifecycle checks passed. The build reported
a nonfatal module cache write restriction. Baseline CI results below
do not verify these uncommitted changes.

### Scale validation

Discard the [first scale result](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596810484).
The pod metrics proxy timed out and tee masked the error. The repeat
uses port forwarding, pipeline failure propagation and a completion check.

[Scale workflow](../.github/workflows/scale.yaml) uses a disposable kind
control plane and worker. Each real watcher follows a synthetic node with
API pod records. The [driver](../scripts/scale.py) injects status updates,
checks pod UIDs and specs, samples working sets and queue counters, and
times crash detection from injection to the node log. It deletes a leader
and a node agent separately. These are test targets. The run does not
measure application container density or prove production capacity.

Measured with `go test -race -count=5 -v ./internal/kube -run '^TestWatcherBurst$'`.
Each local burst revisited 1000 synthetic healthy pod keys with 20
workers and a pod admission threshold of 200 queued keys. Measured p95
time to first cache lookup ranged from 6.68 to 8.83 ms.
This excludes the Kubernetes API, external integrations and remediation.

Proposed test targets for ISS-119, not measured capacity or customer SLOs.
Use an isolated, disposable multi-node lab in dry-run with synthetic workloads.
Start with 1,000 pods and 10 status updates per second for 30 minutes.
Record API request rates and throttling, queue delay, overflow and rescan
counters, memory and leader recovery. During the run, restart the leader
and a node agent. Suggested acceptance limits are p95 event handling below
5 seconds in steady state, recovery within 120 seconds after disruption,
memory below container limits, no lost persistent findings and no workload
writes. Preserve logs with the commit, image digest and cluster topology.

### Baseline evidence

Evidence reviewed 2026-12-15. [Push CI for d944363](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49550445804) passed verification, mutation, Helm E2E and image publication.

| Source | Observed result | Scope |
| --- | --- | --- |
| [CI verification](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49550445804/job/152562972745) | Measured statement coverage 95.0% at the 95.0% floor, strict functions 100%, each counted package at least 90%. Full profile 94.7%. Go scan reported no vulnerabilities. | The gate excludes the HTTP test helper. There is no measured margin at the displayed precision. |
| [Image job](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49550445804/job/152571589598) | Scan, SBOM, push and signing steps passed. Both tags reported the digest below. | Job evidence only. Verify the signature and platform before rollout. |
| Operator log, `make e2e` | Passed after a Docker Hub DNS failure. Dry-run preserved the pod. History and pending approvals survived leadership changes. Replay was refused. TLS webhook and mirror checks passed. | No source SHA established from the supplied run. Replay protection does not prove target freshness. |
| Operator log, `make e2e-raw` | Both roles rolled out, a leader acquired the lease and no forbidden reads appeared during observation. Secret values survived a rerun. Default teardown retained the CRD and explicit cleanup preserved the unrelated namespace. | The test checks namespace isolation inside a disposable cluster. This run predates the cluster ownership fix. |
| Local review | Build, vet, differential lint, Helm lint and byte comparison of regenerated manifests passed. | Local race tests could not bind loopback ports. DNS blocked the Go scan and ShellCheck was unavailable. Use the CI results above for these checks. |

Published reference from the push log for `d944363`:

```text
ghcr.io/supersaiyane/auto-agent-k8s@sha256:0e57e9dac69efe550d8a41a16cefe9f32cc75846d136173ea54d685feba806d5
```

## Remaining work

Start in dry-run with a supervised pilot. See the [single findings tracker](ISSUES.md#open-work)
for priorities, workarounds and acceptance tests. The GitHub open issue search
returned no results on 2026-12-15. Repository findings remain active.

## Historical implementation notes

`docs/plans/PLAN-002-reload-coverage-and-gaps.md`: phase 8 done 2026-10-07
(config package, no env reads outside it, log level, injected clock, coverage
floor 27.9 percent and 100 percent strict set). Phase 9 done 2026-10-07
(injected HTTP clients with httptest tests, no mutable globals, `run()`
extracted with a boot test, leader and CRD tests, ISS-042 fixed; total
coverage 44.6 percent measured). Phase 10 done 2026-10-08: all 17
rows, ISS-040 and ISS-043 to ISS-046 fixed, every new detector tested,
coverage 51.5 percent measured. Phase 11 added from an architect review
(ISS-047 to ISS-058); owner chose option A for 11.1 on 2026-10-08. Next:
11.1 (ADR-001, node and controller roles), then 11.2 to 11.7.
11.1 on 2026-10-08: forwarding, roles, standby proxy and chart topology
done and passing the kind e2e; per-role ServiceAccounts and generated raw
manifests done 2026-10-08; ISS-059 fixed. 11.1, 11.2 and 11.4 are
complete. PR #2 merged 2026-10-08 (c5298ac). 11.8 done 2026-10-08 (ADR-002, ISS-062): watch scope and fix scope; the
gate only suggests outside the fix scope; `/api/scope` and the Settings tab
change the fix scope inside the Helm ceiling (`auto-agent-scope` ConfigMap,
kept across Helm upgrades, audited); a header namespace selector filters
every tab; ISS-064 (guard blind to stored clients) found and fixed. 11.5 done
2026-10-08 (ISS-054, ISS-055, ISS-056): shutdown waits for handlers and
loops before closing the audit log; leader-only Slack notices; `auto-agent
version` and `check-config`; kubeconfig fallback; `KUBE_API_QPS` and
`KUBE_API_BURST`; `run()` split under 50 lines; `cmd` coverage 86.6%
(measured). 11.6 done 2026-10-08 (ISS-057): wiki pages link to their owners,
counts computed or removed, changelog generated from git, docs check test.
11.3 done 2026-10-08 (ISS-050): the chart defaults to the release namespace
(`auto-agent`), `image.digest`, helm test fixed; ISS-065 opened. `make e2e` and
`make e2e-raw` pass on kind. 11.7 done: coverage floor 56.4 (measured),
changelog regenerated. **Phase 11 is complete.** Phase 12 done 2026-10-08
(ISS-039, ISS-034, ISS-035): 20 detectors and 4 leader loops audited and
tested; ISS-066 to ISS-076 found and fixed; every leader check must have a
test. Coverage 70.7% total (measured), floor raised to it. Phase 13 code
done 2026-10-08 (PLAN-002 Part A, A1 to A3): config reload with key-level
detection, Stakater annotations, reloadOn, debounce, staged waves, rollback
on stall, Secrets opt-in, Reloads tab, GUIDE 8.7 and 8.8. `make e2e` and
`make e2e-raw` pass on kind; coverage 72.3% (measured), floor raised.
**Phase 13 is complete.** PLAN-003 done 2026-10-08: the terminal runs from
one command table (get 20 kinds, describe, logs, events, rollout, auth can-i,
agent commands), refuses writes, exec and secrets with the reason, and shows
the table in a panel; ISS-063 fixed. Phase 14 done 2026-10-08 (ISS-033,
ISS-036): per-node DNS, Service and egress probes; sandbox and CNI events;
NetworkPolicy analysis; conntrack and CoreDNS; Ingress TLS secrets. Phase 15 done 2026-10-08: approve to fix (R3), a queue applied once through the gate after a listed Slack approver presses Approve; six fixes live behind it; Approvals tab; ISS-077 (quota ceiling, OPEN) and ISS-078 (queue in memory) recorded. Phase 16 done 2026-10-11: escalation, CRD policy fields, learned thresholds, gitops values file, webhook certificates, tracing and bounded metrics, D6 tests, D8 mutation testing (`make mutation`, own CI job). Phase 17 done 2026-10-11: gitops.mode live through the gate, images.mirror webhook, Argo Rollouts in config reload, every chart key read, floor 83.0 measured (95 target not met, ISS-088). PLAN-002 complete, merged in PR #9 (3620892) on 2026-10-11.
PLAN-001 (PR #1) and PLAN-003 are complete too. Active plan:
`docs/plans/PLAN-004-durable-approvals-and-coverage.md`. Phase 1 done
2026-10-12: ISS-078 fixed, the approval queue is stored in a ConfigMap
(ADR-003) and survives a leader change in the kind e2e. Phase 2 done
2026-10-12: dead runbook code removed (ISS-092), log retention fixed and
tested (ISS-093), ISS-091 fixed, coverage 85.0 percent counted. Phase 3 done
2026-10-12: the pod and node informer paths are tested (watcher.go 98.6
percent), dead helpers removed (ISS-094), coverage 87.8 percent counted.
Phase 4 done
2026-10-12: event history, audit log and baselines tested, their failures
counted (ISS-097), a baselines race fixed (ISS-096), unused correlation and
learning code removed with its doc claims (ISS-095); coverage 89.4 percent
counted. Phase 5 done
2026-10-12: the HTTP API at 95.3 percent, hidden API failures counted
(ISS-098), unwired Slack buttons removed and the wiki corrected (ISS-100);
coverage 92.3 percent counted. Owner question added: ISS-099. PLAN-004 done
2026-10-12: coverage 95.0 percent counted with every package at 90 or more,
both enforced by `make coverage-check` (ISS-088 closed); ISS-101 to ISS-106
fixed in phase 6. No plan is active. Every issue is closed: ISS-025 and ISS-099 fixed,
ISS-077 and ISS-030 closed, ISS-020 accepted by the owner (2026-10-12).

## Previous plan

`docs/plans/PLAN-001-safety-hardening.md`: phases 0 and 1 committed
(3c3d99c, 4082923, 98bb754); phase 2 done on branch `phase0-1-safety`.
Nothing pushed.

## Phase 0

- P0.1 done: `make check-writing` (ratchet over changed files, `ALL=1` for
  the whole repo). Failed on 5 real dashes in touched files, passes after.
- P0.2 code done: `make tools` (pinned golangci-lint v1.64.8, govulncheck
  v1.1.4), `make lint` can now fail, `make vuln`, `make helm-lint`,
  `make verify`, `make verify-full`; CI lint pinned. Run 2026-10-07 with owner approval: `make tools` ok;
  `make lint` found 1 errcheck issue in new code (nodes.go Slack post), fixed,
  then clean; `make vuln` exits non-zero with 18 reachable vulnerabilities
  (ISS-016), so `vuln` stays out of `verify` until P6.2.
- P0.3 done 2026-10-07 (owner approved): `make e2e` passed. Falsified with
  `MODE=fix`: the gate logged `APPLIED delete_pod default/pod/crasher` and the
  test failed as it must; dry-run then passed with a 30s settle wait.

## Phase 1

- P1.1 done: `gate_test.go` fake clientset write recorder, 9 drivers x
  (fix control, 8 blocked states, dry-run log).
- P1.2 done: every write goes through `applyMutation` (`internal/kube/gate.go`).
  ISS-001, 002, 003 fixed; ISS-023 found and fixed.
- P1.3 done: default mode `dry-run` in code, chart, manifest. ISS-008.
- P1.4 done: `TestMutationsOnlyThroughGate` (AST, 11 call sites measured
  2026-10-07); falsified with a planted delete.
- Exit check done 2026-10-07: kind e2e in dry-run, crasher detected, uid unchanged.

## Phase 2

- P2.1 done: node actions only by the agent on that node (`Deps.NodeName`),
  node informer filtered to its own node, eviction skips namespaces outside
  the allowlist. ISS-004.
- P2.2 done: `Deps.Policy()` reads a snapshot from `Deps.Policies` (the hot
  reloader); the reassignment in main.go is gone. ISS-007. Found and fixed
  ISS-026 (reload ignored dry-run).
- P2.3 done: scale and cordon/uncordon are merge patches; rollback re-reads
  and retries on conflict; the AST guard rejects any Update outside
  `RetryOnConflict`; the dry-run log always exists. ISS-013, ISS-027.

## Phase 3

- P3.1 done: bearer token (`DASHBOARD_TOKEN`) on every `/api/` route,
  constant-time compare, 503 when unset; UI sends it from sessionStorage;
  kubectl endpoint limited to allowlisted namespaces; chart Secret keys and
  a NetworkPolicy (default allow from `monitoring`). ISS-005.
- P3.2 done: Slack v0 signature with 5 minute replay window, 503 without a
  signing secret; unwired buttons now say no action was taken (the agent never
  sends them; wiring is P7.1). ISS-006.
- Evidence: kind e2e 2026-10-07, port-forward + curl: no token 401, token
  200, /healthz 200, kubectl -n kube-system refused.

## Phase 4

- P4.1 done: chart RBAC rebuilt from an inventory of the code. Read-only
  ClusterRole plus node patch; workload writes only as a Role per allowlisted
  namespace; lease Role in kube-system pinned to `auto-agent-leader`; config
  Role in the agent namespace; TLS secrets opt-in. `TestRBAC_ChartMatchesCode`
  renders the chart and checks grants both ways; `TestAPIErrorsAreNotSwallowed`
  plus `countAPIError` make forbidden reads visible (found ISS-029).
  `deployment/02-rbac.yaml` is generated by `make manifests`. ISS-009.
- P4.2 done: go1.26.6 builder and distroless nonroot runtime pinned by
  digest; pod runs as 65532 with read-only root, no capabilities, seccomp
  RuntimeDefault; a CHOWN-only init container prepares the hostPath log
  directory. Same hardening in the raw manifest. ISS-010.
- Evidence: kind e2e 2026-10-07: runAsUser 65532, leader lease acquired, no
  forbidden reads after a full detector pass with JOB_INTERVAL=30s and
  QUOTA_INTERVAL=40s. Falsified: a chart copy without `services` failed with
  "forbidden to read services". The first version of this check passed
  vacuously because the 5 minute loop never ran; intervals are now env
  configurable. TLS cert check now runs only with rbac.readTLSSecrets.

## Phase 5

- P5.1 done: `internal/redact` masks keys, tokens, URL credentials, JWTs,
  emails and IPv4 addresses inside every outbound client (LLM, Slack text and
  blocks, GitHub and Jira tickets, PR title and body, Alertmanager
  annotations). `TestOutboundClientsRedact` leaked on all 7 paths before the
  fix and passes after. LLM stays off by default. ISS-011.

## Phase 6

- P6.2 done: k8s.io 0.30.0 to 0.37.1, client_golang 1.18.0 to 1.24.1, klog
  2.120.1 to 2.140.0, aws-sdk-go-v2 1.30.0 to 1.47.1, s3 1.56.0 to 1.114.1;
  `go 1.26.0` with `toolchain go1.26.6`. govulncheck (measured 2026-10-07):
  before 18 reachable (14 stdlib, 4 modules); after module upgrades 16 (all
  stdlib of go1.26.1); after the toolchain pin, none. `vuln` is now part of
  `make verify`.
- P6.1 code done: CI runs `make verify` (with helm for the RBAC test) and
  `make e2e`; the image job builds, scans with Trivy (fixable HIGH/CRITICAL
  fail), writes an SBOM, pushes semver/sha/latest tags and signs the digest
  with keyless cosign. Not proven: needs a push, which waits for the owner.

## Phase 7

- P7.1 docs corrected: escalation chain, learning thresholds, `gitops.mode`
  and `images.mirror` documented as not wired (checked against code). Wiring
  or removal waits for the owner (ISS-012).
- P7.2 done: dry-run no longer spends the blast radius (ISS-022); every
  dashboard route respects the allowlist, proven by a sentinel test over the
  route table (ISS-028); breaker, blast radius, lease namespace and loop
  intervals configurable, container log path fixed (ISS-015 part); discarded
  errors 48 to 26 with a guard for `x, _ := client...` (ISS-014); repository
  dash free, check-writing scans everything (ISS-024).
- P7.3 done: version via ldflags, module path renamed, README rewritten
  (every test it names exists, checked by grep); /healthz decision recorded
  (ISS-018).

## Evidence (measured 2026-10-07)

`go build ./...` ok, `go vet ./...` ok, `go test -race ./...` ok,
`helm lint` ok, `make check-writing` ok, `make lint` ok, `make e2e` ok;
`make vuln` fails on ISS-016 as expected. `internal/kube` coverage 10.0 to
23.6 percent; changed functions 75 to 100 percent.

## Done

- 2026-10-07: review of the repository, findings recorded as ISS-001 to
  ISS-021 in `tasks/ISSUES.md`; project rules adopted in `CLAUDE.md`.
