# Status

Updated 2026-12-17 for [v1.2.0](../docs/releases/v1.2.0.md). [Backlog and staging on hold](../README.md#upcoming-features). Earlier [tested revision ba5f142](https://github.com/supersaiyane/auto-agent-k8s/commit/ba5f142ff8405d0e01c00622ecede561d3e581e5).

[PLAN-009](../docs/plans/PLAN-009-asrf.md) records ASRF as a deferred proposal after the v1.2.0 merge. The [development handoff](../docs/plans/PLAN-009-development.md#start-here) was prepared on 2026-12-18. Start with the isolated ASRF-01 policy tests when authorized. No runtime changes or rollout approval.

**ISS-134** closed after the successful rerun on 2026-12-17. The first option 52 run recorded 36 policy writes and 18 conflict retries. It failed on pod comparison and the cluster was removed. The original check assumed the pod was bound at creation. The corrected runner checks the assigned node and rejects other changes. A regression covers replacement, reassignment and container edits.

**TEST-12 local profile** on 2026-12-17. Option 52 adds a direct watcher queue histogram, recoverable faults and concurrent policy writes. Watcher race tests, cluster isolation and offline evidence checks passed. The host run passed with 3/3 faults detected and recovered on unchanged pods. Measured 111 queue observations with a p95 upper bound of 0.1 ms. Policy version 1264 retained 36 writes after 18 conflict retries. One reservation won and replay was denied. No HTTP 429 responses, watcher overflows or rescan retries were observed. Sampled peak working sets were 13.54 MiB per controller and 12.91 MiB per watcher. The disposable cluster was removed. TEST-12 closed on 2026-12-17 after the project owner accepted the local profile and limits. Staging remains separate.

Option 52 log `/tmp/auto-agent-workload-v2.log` SHA-256 `d4ef3c5607872f52195b8385944c428d92af00cfb189a417d311095982fce542`.

**Local batch** on 2026-12-17. Option 51 passed 16/16 suites in 1905 seconds on the host, including Chrome, mutation testing and all 10 reloader scenarios. Measured Go coverage was 95.1%. Logs confirm 15 disposable cluster removals.

TEST-12 detected 60 incidents across 18,000 synthetic updates. Measured p95 detection latency was 8.96 ms. No HTTP 429 responses, watcher retries or overflows were observed. The reservation race had one winner and replay was refused. See option 52 for queue measurements.

Summary `/tmp/auto-agent-all-1i2v547u/summary.txt` SHA-256 `8dbbe3e6d416f5ef3582e52111e08a3ce95a4e11bb5a25217a18794178b4e6ca`. Detailed soak log SHA-256 `0e039d68b784d33b1edbc1bf5d2090b270f02177677303cdc8d6cf18b17024b7`.

**TEST-14** on 2026-12-17 has a [runtime and cost review](../docs/plans/PLAN-008-e2e-safety.md#test-14-runner-budget-and-release-checks). Additional runs remain manual pending a decision. Existing CI triggers are unchanged.

**DOC-06** on 2026-12-17 passed offline checks and 3/3 live installation paths on Kubernetes v1.35.0 ARM64. Script, manual YAML and local Helm each reported both roles ready in dry-run, CrashLoopBackOff and a simulated deletion with unchanged pod UID and spec. All disposable clusters were removed. Helm uninstall left the namespace, leader Lease and CRD until cluster deletion. The unaided first-time reader trial remains open.

Option 50 local image ID `sha256:8272ccb59eaf3696dd2ea4d441c28a71f8af89c28cbd5dddc006a1b6ad757fa6`. Log `/tmp/auto-agent-wiki.log` SHA-256 `c0e0f10dd4ac4c6ac0affb263e0b1cb084cbba8a38fe0dd1624393beded035fa`.

**TEST-12** on 2026-12-17 missed load-56. The ledger race and controller and watcher recovery passed. The API reported no HTTP 429 responses. Resource sampling had long gaps. The cause of the missed finding remains unconfirmed. All 9 offline runner tests passed after ISS-133 changes. Option 49 passed on 2026-12-17. The synthetic run detected 60/60 incidents across 18,000 updates in 1799.9 seconds. Measured p95 detection latency was 9.08 ms. Controller and watcher recovery took 15.00 and 15.01 seconds. Sampled peak memory per controller and watcher was 27.37 and 18.92 MiB. No HTTP 429 responses, watcher overflows or retries were observed. The shared budget race had one winner and replay was refused. The cluster was removed. This earlier run measured end-to-end detection only.

**TEST-11** passed on 2026-12-17. Helm returned to the candidate after a v1.0.1 rollback. The shared ledger was restored from the isolated dry-run snapshot. Review GUIDE section 4.5 before any real rollback.

**Parallel validation** on 2026-12-17 uses option 48. Each suite has a dedicated cluster, log and result. No scheduled jobs or publication enabled.

**TEST-09** on 2026-12-17 uncovered ISS-132. The regression now verifies the Slack client result. Offline checks and option 47 passed on kind with local receivers. Detection continued through the outage. Alerts and tickets recovered while Slack timed out. Each receiver accepted the new incident once after recovery. External delivery and replay of missed messages were outside this test.

**TEST-08** passed 7 offline PVC cases under the race detector on 2026-12-17. The first kind run timed out binding the shrink and rejection fixtures. Offline checks passed with the revised binding wait. Option 46 passed all 7 cases on kind. The approved request changed to 3Gi. Other requests stayed at 2Gi. All replays were refused. The fixture has no backing disk. Physical growth remains unverified.

**TEST-04** passed on kind on 2026-12-17. The denied rollback sent one escalation to the local receiver. The breaker blocked the next attempt after the deduplication window expired. The authorized client restored revision 1. Kubernetes confirmed one ready, updated and available replica before cleanup.

**TEST-01** passed on kind on 2026-12-17. ISS-131 fixed. The successor read the claim while the result was pending and refused replay. The old term blocked further dispatch. One suspended Job, one reservation and one success audit remained.

**TEST-03** passed on kind on 2026-12-17. An interrupted target read left zero reservations until a new approval succeeded. A lost creation response retained the reservation. The fresh request checked the live target and hit the hourly cap. Each case ended with one Job.

**TEST-06** passed on kind on 2026-12-17. After two API conflicts the breaker blocked two attempts, including one after the conflict cleared. A second client observed the successful write after reset.

[TEST-07](ISSUES.md#reloader-e2e-tests) 10/10 reloader cases passed across local kind runs through 2026-12-17. The e2e-reloader job must pass before image publication. The [PR #26 reloader job](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/50013896521/job/154171548629) passed all cases. All seven safety scenarios passed. The disposable clusters were removed.

[User documentation](ISSUES.md#user-documentation) is underway. See the [beginner walkthrough](../docs/wiki/01-overview.md) for a first incident.

**ISS-124** closed after REL-01 and REL-05 confirmed sequential rollout and recovery on kind.

**TEST-02 and ISS-125** passed on kind on 2026-12-17. The denied request was audited. After scope restoration, its replay created no Job and a fresh approval created exactly one. **ISS-130** closed on the full Helm rerun. The original pending approval survived leader replacement, created one Job and refused replay. The ConfigMap recorded the approver. RBAC, webhook TLS and mirror checks passed. The runner removed its cluster.

**ISS-128** closed locally after REL-08 confirmed one revision with both
updated values. REL-10 passed synthetic Secret rotation and recovery.

**ISS-126 and TEST-05** passed on kind on 2026-12-17. The scaler refused both directions after an HPA appeared and honored a lower maximum after CPU sampling. Each case recorded the expected refusal without changing the Deployment.

**ISS-129** closed for takeover by an existing standby during a ConfigMap rollout. REL-06 verified one revision per Deployment. Cold replacement and Secret handover were not tested.

**ISS-127 and TEST-10** passed on 2026-12-17. The [option 43 checks](../docs/plans/PLAN-008-e2e-safety.md#check-scaling-ownership-and-audit-exports)
found the masked synthetic detail in both live exports and local audit JSONL.
Controller logs contained no marker. Terminal, ticket and notification
checks used offline fixtures. Historical files were not rewritten or audited.

The [review register](ISSUES.md) records fixes and decisions. No review
findings remain open. Staging and CI evidence are tracked separately.

## Changes since v1.0.0

| Revision | What changed | Operator action |
| --- | --- | --- |
| [v1.0.1](https://github.com/supersaiyane/auto-agent-k8s/tree/v1.0.1) | MIT license and README badges | No remediation change |
| [PR #23](https://github.com/supersaiyane/auto-agent-k8s/pull/23) on master | Node remediation opt-in, conditional RBAC, policy readiness and precedence, scheduled check cancellation on lease loss | [Review the upgrade checklist](../docs/GUIDE.md#45-upgrade-and-uninstall). That revision used the older image default. |
| Same merge | Go 1.26.12, x/net v0.64.0 and digest-pinned builder. Image publication waits for mutation checks and uses the scanned build. | The [push workflow](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49545769920) passed. Match the chart to the deployed digest. |
| [PR #25](https://github.com/supersaiyane/auto-agent-k8s/pull/25) on master | Shared policy reservations, guarded approvals, dry-run simulation, watcher retries and release validation | Upgrade all roles together in dry-run. Review queued approvals and allow the old policy window to expire. |
| [v1.1.0](../docs/releases/v1.1.0.md) | Versioned release assets, OCI chart and staging checklist | Validate in dry-run. Review [deferred features](../docs/plans/README.md#deferred-work) separately. |
| [v1.2.0](../docs/releases/v1.2.0.md) | [PR #26](https://github.com/supersaiyane/auto-agent-k8s/pull/26) merged with the full history. | Verify the release digest before a supervised pilot. |

## Validation

### Verified release

For v1.2.0, use [GitHub Releases](https://github.com/supersaiyane/auto-agent-k8s/releases/tag/v1.2.0)
and the digest recorded in its `image.txt`. The prior [master run at acfa8b2](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49714416865)
passed verification, mutation tests, both E2E paths, image publication and
fresh installation. The digest below belongs only to its earlier baseline.

#### Historical verification at ba5f142

[Image publication](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49601005644/job/152754946485)
produced the signed image below and the chart artifact
`chart-ba5f142ff8405d0e01c00622ecede561d3e581e5`.
The first verification failed when Helm returned before the node was ready.
On 2026-12-16 the [fresh kind install](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49714104052/job/153141496342)
downloaded that artifact, verified the image signature against the master
workflow identity and waited for both rollouts. All ready controller and node
image IDs matched the digest. No image override was used.

```text
ghcr.io/supersaiyane/auto-agent-k8s@sha256:b6cdeaf9f1ad39ef1e05b9708bf05fd93691ff4aed34173faa140c0430e0449f
```

The source default at that revision was `1.0.0`. Do not use that tag for the pilot.

### Remote verification

[PR #25](https://github.com/supersaiyane/auto-agent-k8s/pull/25) passed
[verification](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596370300/job/152727382467).
Measured coverage was 95.1% against a 95.0% floor with each counted
package at 90% or above and the strict set at 100%. The Go vulnerability
scan found no vulnerabilities. [Mutation testing](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596370300/job/152729774998)
detected all 198 measured mutations across the targeted packages.

[Helm E2E](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596370300/job/152729774979)
confirmed the controller and node service accounts could reserve capacity,
only one could take the final slot, and the ledger survived failover and
upgrade. The new leader rejected a replacement CronJob, created one Job
for the unchanged target and refused replay.

[Raw E2E](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596370300/job/152729775093)
passed installation, secret preservation, RBAC and scoped teardown.
The [isolated negative test](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49598575569)
copied the image job dependencies and condition, replacing publication
with an inert step. Only the raw prerequisite failed by design. GitHub
skipped the image job.

### Local changes after d944363

**Local checks on 2026-12-15.** The cluster protection
test passed again. Docker denied socket access during `docker info`, before
any registry lookup. Live tests ran on GitHub. [PR #25](https://github.com/supersaiyane/auto-agent-k8s/pull/25)
started remote validation. The [first run](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49595807445)
flagged the missing sentinel declaration for ISS-115. Registered
`ErrApprovalStale` alongside the other approval errors. The release job
now checks the image signature, installs the downloaded chart without
overrides and checks live controller and node image IDs (ISS-122). See the [tracker](ISSUES.md) for resolutions.

On 2026-12-15 the stub test reproduced deletion of an existing cluster on
both original paths. After ISS-120, `sh scripts/test-e2e-cluster.sh` passed
with sh, dash and bash as the runner shell. It checks collisions, list and
creation failures, downstream errors, retention, changed identity and
cleanup on success or deletion failure. The workflow now requires raw E2E
before publication (ISS-121). A local YAML check confirmed the dependency.
Docker socket access was denied and ShellCheck was unavailable. See the remote results above.

### ISS-113 verification on 2026-12-15

Before the change, `TestBudgetLastSlotAcrossAgents` allowed a second write
during the first action and another after restart. The same scenario now
blocks both. [Budget tests](../internal/kube/budget_test.go) passed under
the race detector, including a conflict with a competing reservation.
The local Kubernetes package run measured 92.9% statement coverage with
network listener tests excluded. The new budget file and `applyMutation`
measured 100% statement coverage. Build, vet, differential lint and Helm
lint passed. The [kind test](../internal/kube/budget_kind_test.go) compiled.
The live run and mutation checks passed. The published
baseline image below does not contain the shared budget.

### Safety and watcher regressions on 2026-12-15

| Finding | Observed locally | Scope and follow-up |
| --- | --- | --- |
| ISS-115 | A replacement HPA was modified before the change. Revalidation now blocks it after a simulated restart. Both valid and stale cases passed for all supported fixes. Approval error mapping passed. | Passed live failover, replacement refusal and replay checks |
| ISS-117 | The original preview let repeated repairs and cleanup exceed their separate limits. Replay against live gate decisions, a concurrent last slot and hourly expiry passed. | Cross-agent simulated attempts are outside the local model |
| ISS-118 | The previous full-pool test required dropping events. The replacement checks deferred work, retry counters, current state, cancellation and a single fake-client repair. | [Sustained status traffic passed](#scale-validation) |
| ISS-014 | Full package lint exposed pre-existing unchecked revision parsing and test setup. Malformed and negative revisions were accepted before the fix. The regression and unrestricted lint checks on kube and ratelimit passed afterwards. | No claim about unrelated packages |
| ISS-122 | The packaging script refused a malformed digest. A synthetic valid digest appeared in both packaged workloads. | [Signature and clean install passed](#verified-release) |

An earlier local race run measured 93.2% statement coverage for
`internal/kube`, 100.0% for `internal/ratelimit` and
100.0% for `internal/obs`. Listener-dependent tests were excluded
locally due to socket restrictions. Build, vet, differential lint, chart
lint and the stubbed cluster lifecycle checks passed. The build reported
a nonfatal module cache write restriction. The baseline below predates PR #25.

### Scale validation

Discard the [first scale result](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49596810484).
The pod metrics proxy timed out and tee masked the error. The repeat
uses port forwarding, pipeline failure propagation and a completion check.

[Scale workflow](../.github/workflows/scale.yaml) uses a disposable kind
control plane and worker. Each real watcher follows a synthetic node with
API pod records. The [driver](../scripts/scale.py) injects status updates,
checks pod UIDs and specs, samples working sets and queue counters, and
times crash detection from injection to the node log. It deletes a leader
and a node agent separately. The run does not
measure application container density or prove production capacity.

Measured with `go test -race -count=5 -v ./internal/kube -run '^TestWatcherBurst$'`.
Each local burst revisited 1000 synthetic healthy pod keys with 20
workers and a pod admission threshold of 200 queued keys. Measured p95
time to first cache lookup ranged from 6.68 to 8.83 ms.
This excludes the Kubernetes API, external integrations and remediation.

**ISS-119 passed on 2026-12-15.** Measured 60 persistent findings in 30 minutes at 10.00 status updates per second. Detection p95 was 4.46 ms. Leader and watcher recovery took 15.00 and 15.01 seconds respectively. Pod identities and specs were unchanged. [Scale log](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49597934729/job/152732923933)

The test used 1,000 synthetic pod records at revision `7c280ed`.
Measured cluster traffic averaged 15.65 requests per second with
0 HTTP 429 responses. The largest sampled agent working set was
21.17 MiB. The image ID was
`sha256:d2d61643b18524e8cc469b5308ed4e9fd3a3ce8a29bdab01a6d92cc47e0f883e`.
Recovery uses readiness and lease observations. Detection latency measures
injection to the watcher log. No application containers ran for the synthetic
records. Size a production pilot separately with representative applications.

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

### PLAN-008 local safety verification

On 2026-12-16, `make e2e-safety` passed the offline race tests, runner
checks and live kind scenarios. The [measured results](../docs/plans/PLAN-008-e2e-safety.md#evidence)
cover an allowed preview, a policy refusal, scope enforcement, an applied
delete, revoked authorization and invalid or missing policy storage.
The cluster was removed. These checks follow v1.1.0. The CI safety job
runs alongside Helm and raw tests and is required for image publication.

## Remaining work

Backlog work is on hold as of 2026-12-17. The [project tracker](ISSUES.md#open-work) records
the staging sequence, remaining safety tests and deferred development.
STG-01 preflight on 2026-12-17 rendered the source chart locally with
the example pilot namespace. The controller and watcher rendered in dry-run
mode with an empty repair scope and ceiling, and node remediation disabled.
The source chart used a tag. Verify the packaged chart, signed image digest,
operator and target architecture before deployment. No staging cluster was
changed.

When staging resumes, start with STG-01. The [post-release CI run](https://github.com/supersaiyane/auto-agent-k8s/actions/runs/49724783989)
confirmed the first PLAN-008 scenarios and clean installation.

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

## Platform evidence on 2026-12-17

Option 48 measured Kubernetes v1.35.0, linux/arm64, chart 1.1.0 and local image ID `sha256:0fc6c1a72586eb797f36ae2e795084bb9c6e4d5d0af7daf65066bbb4e97e70ef`. Both agent roles became ready. The Helm test passed.

| Target | Evidence | Limit |
| --- | --- | --- |
| Linux AMD64 | v1.2.0 release target. Local Go cross-build produced a static x86-64 executable. | Verify the signed image on the selected staging nodes. |
| Linux ARM64 | Native kind install and Helm test passed with a matching local image. The cross-build passed. | The signed release and full safety matrix still need validation. |
| Kubernetes v1.35.0 | [PLAN-008](../docs/plans/PLAN-008-e2e-safety.md#evidence) records seven earlier kind cases. | The clean install used ARM64. Earlier safety runs did not record the architecture. |

For each platform run, record the server version, node OS and architecture,
chart version and resolved image digest. Confirm a clean install, both roles
ready and the safety suite passing before expanding the support matrix.
