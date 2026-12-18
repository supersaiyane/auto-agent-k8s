# ASRF implementation plan

**Status** Planning complete on 2026-12-18. Development on hold. Start at A when the owner resumes ASRF. No release assigned.

**Goal** Detect suspicious automation and bound authorized repairs without widening what Auto-Agent can do.

**Architecture** Evaluate immutable policy snapshots in Go. Keep the existing mutation gate authoritative for workload writes. Add observation first. A later independent check may veto an action. A worker's own checks cannot prove independent enforcement.

**Stack** Use the repository Go toolchain, existing Go tests, Helm and disposable kind fixtures. The first change needs only Go and the existing checkout.

**Scope** Read [PLAN-009](PLAN-009-asrf.md), [project rules](../../CLAUDE.md) and [the tracker](../../tasks/ISSUES.md#development-roadmap). The tracker owns status. Letters below name proposed increments, not new issue IDs. The interfaces and fixtures are design proposals.

## Start here

The reviewed baseline is master at `37f49e1` after PR #27. The released runtime is v1.2.0. Start from current master, retaining any newer fixes. Inspect changes to policy and gate behavior since the reviewed baseline. Preserve local edits and resume an existing feature branch if present.

```sh
git status -sb
git log -1 --oneline
git diff 37f49e1..HEAD -- internal/policy internal/kube/gate.go internal/kube/budget.go
go version
go test -count=1 ./internal/policy
go test -count=1 -run '^TestMutationsOnlyThroughGate$' -v ./internal/kube
```

Confirm the named test ran. Record the revision and baseline results. If a check fails, reproduce it on unchanged master and record the finding before a fix. For a clean, current master with no existing ASRF branch, use `git switch -c feature/asrf-policy`. Work locally, one increment at a time. Stop after A for review. No publishing, cluster access or deployment is needed for A.

## A. ASRF-01 policy evaluation

Start with a pure function. It must have no API client, filesystem, network, global state, clock reads, model, configuration loader or controller hooks. Use a separate package to avoid changing [existing policy modes](../../internal/policy/policy.go). Keep the following contract internal to the module.

```go
// Proposed internal/asrf/policy.go
type Target struct {
    Namespace, Kind, Name, UID string
}
type Request struct {
    Target Target
    Action string
}
type Rule struct {
    Namespace, Kind, Name string
    Allow, Deny []string
}
type Snapshot struct {
    Revision string
    ExpiresAt time.Time
    Rules []Rule
}
type Decision struct {
    Eligible bool
    Reason, Revision string
}
func Validate(s Snapshot) error
func Evaluate(s Snapshot, req Request, now time.Time) Decision
```

An eligible result means the request passed this filter only. It never grants permission. A missing or invalid policy cannot authorize a protected action. Compatibility bypasses the evaluator entirely.

- [ ] **A1. Write the failing tests.** Create `internal/asrf/policy_test.go` in package `asrf`. Use a fixed UTC time, a snapshot expiring one minute later, revision `r1`, and a synthetic target `lab/Deployment/api` with UID `u1`. Use exact, case-sensitive strings. The proposed first action vocabulary contains only `config_reload` and `delete_job` from [reload.go](../../internal/kube/reload.go) and [jobs.go](../../internal/kube/jobs.go). Use `config_reload` for the Deployment fixture. Test `delete_job` separately on a synthetic Job. This filter does not establish target ownership or action compatibility. Run the focused command below and confirm the missing implementation explains the failure.
- [ ] **A2. Validate snapshots.** Require a nonblank revision, nonzero expiry and exactly one global rule with empty scope. Other scopes are namespace alone or namespace plus kind and name. Reject partial selectors, wildcards, duplicate scopes, unknown actions, blank values, duplicate entries and overlap within a rule. Require a nonempty allow list per rule. Use explicit lists for all scopes. Return errors without echoing inputs.
- [ ] **A3. Evaluate deterministically.** Validate first. Reject a zero clock or a request missing any target field or action. Reject at or after expiry. Match global, exact namespace and exact workload. Any matching deny wins. Otherwise intersect matching allow lists. Test both rule orders. Never mutate input or include raw evidence in a reason. Return the validated revision, or empty on invalid policy. The same function serves simulation.
- [ ] **A4. Prove the contract.** Add a parallel read test, compare input with a deep copy after evaluation and exercise every row below. Run both commands, confirm named tests executed, then inspect coverage. Apply the repository floor of at least 80 percent per changed package and any stronger existing checks.
- [ ] **A5. Commit locally.** Update `project_map.md`, the PLAN-009 row in `tasks/ISSUES.md`, `tasks/STATUS.md` and the resume point in `docs/checkpoint.md`. Record the tests and that no runtime uses the package. Review the diff for unrelated changes. Suggested commit subject is `feat: evaluate ASRF policy snapshots in isolation`. Leave ASRF open.

```sh
go test -v -count=1 -run '^Test(Validate|Evaluate)' ./internal/asrf
go test -race -count=1 -cover ./internal/asrf
```

| Test input, in evaluation order | Eligible | Exact reason |
| --- | --- | --- |
| Missing snapshot, malformed rule or duplicate scope | false | invalid_policy |
| Empty UID, blank action, cluster-scoped target or zero clock | false | invalid_request |
| Clock equal to or beyond expiry | false | expired |
| Global deny and narrower allow, or matching workload deny | false | denied |
| Valid action missing from any matching allow list, unknown request action or case mismatch | false | outside_allowlist |
| Allowed everywhere, with an unrelated namespace deny | true | eligible |

For a global deny fixture, allow the other action globally so the snapshot remains valid. Verify an expired revision cannot become usable by replaying the request. A requires a UID but does not verify its provenance. Identity binding belongs to C.

## Dependency order and acceptance tests

Each row starts with a failing test for the stated outcome, then the smallest implementation, a passing focused test and a local commit with tracker evidence. Split the row by requirement when separate reviews are useful. Paths below are relative to the repository. New files are proposals. Privacy protections apply from the first fixture onward.

| Increment and dependency | Implementation surface and decision | Required proof |
| --- | --- | --- |
| B after A. ASRF-14, ASRF-15, remaining ASRF-01 | Add `internal/asrf/profile.go` and tests. Extend `internal/config` and `internal/policy/reload.go` only after schema review. Operator-controlled config starts in Compatibility. Validate before atomic replacement. Restore a reviewed revision as a fresh version. Exceptions require owner, reason, scope and expiry and cannot override a deny. | Default Helm and raw installs keep current behavior and RBAC. Bad reload retains a valid snapshot until expiry. Unauthorized updates fail. Observe emits only redacted decisions. Reject Defend and Adaptive until their prerequisites pass. |
| C after B. ASRF-06, ASRF-07, ASRF-08 | Add `internal/asrf/objective.go` and `progress.go` with tests. Bind trusted actor, task ID, target UID, action, policy revision and deadline. Review `internal/kube/approval_identity.go` and `budget.go` before reusing storage. Reserve elapsed time, API call and retry budgets across leaders. Measure progress from trusted state changes. | Table tests reject changed objectives from logs, annotations, callbacks or model text. Simulate stale UID, no progress, simultaneous reservations, retry after revocation, deadline equality and failover. Assert no duplicate spend or reset. |
| D after C and boundary review. ASRF-09, ASRF-10 | Record an ADR in `docs/adr/` comparing an external admission check with a separately authorized executor. Map controller, node, approval, cleanup and settings paths. Prototype a fake verifier in `internal/asrf` before adapting `internal/kube/gate.go`. Bind decisions to task, action, object version and expiry. | Simulate verifier outage, revoked approval, replay, leader loss and independent stop. Refuse new protected writes before invoking Apply, preserve observation and audit a bounded reason. Prove a worker cannot bypass the boundary in a disposable cluster before allowing Defend. |
| E after B and audit review. ASRF-05, ASRF-02, ASRF-03, ASRF-04 | Start with synthetic audit metadata in `internal/asrf/testdata` and a read-only adapter. Model inert decoy ownership, rotation and cleanup. Correlate with behavior using deterministic rules. Keep real credentials, live lures and adaptive scoring out of the first lab. | Replay benign scanner, suspicious access, repeated events and unavailable audit feed. Report false positives, misses and unknown coverage separately. Rotation leaves no live credential. A signal alone never triggers a write. |
| F after C and E. ASRF-12, ASRF-13 | Correlate redacted decisions with `internal/kube/auditlog.go`. Add authenticated, read-only views under `internal/httpapi` and bounded metrics under `internal/obs`. Define retention and deletion before persistence. | Test duplicate events, cross-namespace access, expired records, restart and unavailable data. Verify no raw payload, token or high-cardinality identity reaches outputs. Run with model integration disabled. |
| G after D and F. ASRF-11 | Use `internal/kube/gate_preview.go` for proposed recovery. Record before-state, owner, expiry and rollback preconditions. Reuse approvals and the single gate. Begin with simulation only. | Verify protected namespaces, cancellation and explicit human approval. Test rollback against the original UID and refusal after unrelated edits. Uncertain outcomes require reconciliation before retry. No autonomous containment from detection alone. |
| H after each integration and before release. ASRF-16, ASRF-17, ASRF-18 | Extend `scripts/workload_lab.py`, existing safety, recovery and rollback suites, Helm and raw installation tests. Document operator controls and clean removal. | Exercise failover, storage outage, disconnected operation, upgrade, downgrade and uninstall. Compare resource use and detection quality against the same disabled workload. Verify no extra permissions, installed decoys or orphaned state remain after removal. |

## Review and release boundaries

- Before B, map existing service accounts, external data flows, policy readers and mutation paths. Record trust assumptions, rollback owner and the default chart and raw manifests. Keep the existing dry-run default. ASRF profiles never change the operator's remediation mode.
- Before D, agree on who controls the independent boundary, how revocation propagates, how to handle in-flight writes and how to recover if it fails. Review [the existing gate](../../internal/kube/gate.go), [approval persistence](../adr/ADR-003-durable-approval-queue.md) and [budgets](../adr/ADR-004-policy-budgets.md). A local fake proves only the contract.
- Before E, confirm audit availability, allowed fields, retention, lab ownership and removal procedure. Missing telemetry means unknown coverage. Before G, obtain explicit authorization for each real action class and its rollback.
- For integrated changes run `make verify`, then the relevant `make e2e-safety`, `make e2e-recovery`, `make e2e-rollback` and `make e2e-workload` on disposable clusters. Add ASRF-specific assertions before counting these as evidence. Use `./run.sh 51` for the full local regression after registering the new scenarios. Never target the caller's cluster.
- Compare Compatibility, Observe and approved Defend runs on identical fixtures. Record CPU, memory, API calls, queue and decision latency, false positives, misses and recovery time. Agree on limits before the run. A failed or missing limit blocks rollout. Adaptive detection and AI advice remain separate opt-ins with no authority to permit writes.
- Record revision, profile, fixture, command, expected and observed result, redacted evidence, remaining risk and next step in the existing tracker. Keep independent review, staging approval and release approval separate. Do not close PLAN-009 on unit tests alone.
