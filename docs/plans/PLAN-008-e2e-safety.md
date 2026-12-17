# PLAN-008 | Remediation safety tests

**First scenarios verified locally on 2026-12-16.** The Helm smoke test disables restarts
for its crashing pod. A surviving pod can mean either a policy refusal or
dry-run. The independent runner requires a matching audit and checks the
object state for each decision. It uses a fresh kind cluster with test
credentials, isolated namespaces and node remediation disabled.

## Run locally

From the repository root, use a machine with Go, Docker, kind, kubectl,
Helm and access to the build images. The safety target is independent of
the browser, full Helm and raw smoke suites.

```sh
make test-safety
docker info
make e2e-safety
# Run a single live case after a failure
make e2e-safety CASE=policy
```

### Check scaling ownership and audit exports

Both checks passed locally on kind on 2026-12-17. The [tracker](../../tasks/ISSUES.md#open-work) records the log checksum and cleanup.

Run `./run.sh 43` or `make e2e-safety CASE=review` separately from the
seven default cases. Both checks share one disposable cluster. The chart
runs in dry-run mode. The Go test runs the production scaling function
in fix mode against its own paused Deployments in new test namespaces.

| Check | What must pass |
| --- | --- |
| ISS-126 | During controlled CPU sampling, create a real HPA before scale-up and scale-down decisions. In a third case, lower the in-process policy maximum. Each case needs the matching blocked audit and an unchanged Deployment generation, UID and replica count. |
| ISS-127 | Write a synthetic audit detail through the local JSONL writer and forwarder. Confirm the masked detail in the dashboard audit API and the controller history export. Check controller logs for the marker. |

The CPU inputs are synthetic. This does not measure metrics-server latency
or guarantee atomicity between a late HPA creation and a Deployment patch.
The export test covers new records only. Historical files and raw forensic
bundles still require private review. Look for both subtest passes,
`safety: PASS review` and successful kind cleanup.

The offline target exercises the real handler with fake Kubernetes clients
and checks script orchestration with stub commands. It cannot prove cluster
permissions, informer delivery or forwarding to a controller.

## First scenarios

| CASE | Setup | Required evidence |
| --- | --- | --- |
| dry-run | A matching policy permits a restart and limits attempts | Unblocked simulated delete, same UID and spec, no ledger reservation |
| policy | Fix mode, restart denied by matching policy | Policy-specific blocked decision, original pod intact |
| scope | Watched namespace outside the fix scope | Suggestion with the scope reason, original pod intact |
| repair | Fix mode, eligible standalone pod | One successful delete audit and Kubernetes NotFound for the pod |
| rbac | Revoke the node agent write binding in a fixable namespace | Forbidden delete failure and original pod intact |
| corrupt | Capped policy with invalid ledger data | Invalid budget refusal and original pod intact |
| missing | Capped policy without its budget ConfigMap | Budget read refusal and original pod intact |

Each case uses a distinct pod. The repair fixture has no controller, so
this checks deletion and duplicate suppression, not application recovery.
Only initial scheduling may change a preserved spec. The observation window
is configured for ten seconds after the expected audit and state agree.
A timeout, missing audit, repeated decision or wrong result fails the run.
A typo in CASE stops before creating a cluster. The full sequence deletes
the dry-run fixture before enabling fix mode. Ledger faults run last.
Never point these fixtures at a shared environment. See [cluster ownership](../GUIDE.md#isolated-test-clusters).

## Follow-up coverage

Use existing [live tests](../../tasks/STATUS.md#remote-verification) for
last-slot contention, approval replay, leadership changes, upgrades and
teardown. Next, interrupt a live action during lease loss, change policy
while approval is pending, and test API recovery without duplicate writes.
Then cover rollback, HPA coexistence, circuit breaker recovery, reloads,
PVC constraints, integration outages, redaction and release migration.
Keep extended soak and Kubernetes and architecture compatibility runs
separate from fast feedback. These follow-ups are proposed work.

## Evidence

The local `make e2e-safety` run on 2026-12-16 passed all 7
cases on kind with Kubernetes v1.35.0.
The runner confirmed each decision and pod state, then removed the test
cluster. The RBAC case passed because Kubernetes refused the delete.
These results cover post-release [ISS-123](../../tasks/ISSUES.md#fixed).

| Case | Observed audit | Measured evidence check time |
| --- | --- | ---: |
| dry-run | simulated | 18.08 s |
| policy | blocked | 28.11 s |
| scope | suggested | 24.11 s |
| repair | success | 24.10 s |
| rbac | failed | 26.10 s |
| corrupt | blocked | 28.12 s |
| missing | blocked | 30.13 s |

Times cover the evidence checks, including the observation window. They
exclude the image build, cluster setup and cleanup.

Local log SHA-256 for `auto-agent-safety.log` is
`673088a36b88a152e20fbf7d5d71297c9b3113c5415b06d70b8825625a3813f6`.

## TEST-01

Option 44 transfers a Kubernetes Lease while a Job creation response is
held back. The successor reads the saved approval before the result arrives
and refuses replay. The first client finishes recording the result and
cannot dispatch another change. This exercises graceful cancellation.
Abrupt process termination is outside this scenario.

## TEST-03

Option 44 injects client errors while keeping a second client available for
verification. A failed read must leave zero Jobs and reservations until a
fresh approval succeeds. A timeout after creation must leave one Job and
one reservation. A new proposal rechecks the target and hits the hourly
limit. Both original approval IDs must refuse replay.

## TEST-06

Option 44 probes the repair gate with a ConfigMap in a separate namespace.
Two creates fail because the object exists. The breaker blocks the third
attempt. Removing the object must leave the fourth attempt blocked. After
the five second window a second client verifies the successful write.
The virtual clock test covers the exact reset boundary.

## TEST-04

Option 45 waits for ProgressDeadlineExceeded before testing the scheduled
rollback path. A namespace reader must receive an update denial. A local
HTTP receiver counts escalation requests. With a one second deduplication
window and a breaker threshold of two, the next scan must report the
breaker and send no new page. A fresh authorized client must restore the
previous template and kubectl must confirm one ready, updated and available
replica. The runner shares the cluster ownership checks used by option 44.

## TEST-08

Option 46 binds each claim to a separate test volume before proposing an
expansion. A second client checks the original claim UID and requested size
after the decision and replay. The unsupported class, missing class,
revoked permission to expand, stale version, shrink and rejection cases
must preserve the initial request. The approved case must increase it.
These fixtures test Kubernetes API behavior. Physical resizing requires
a separate staging check with a storage driver.

## TEST-09

Option 47 waits for a separate Deployment to exceed its progress deadline
in each phase. The test uses suggest mode and disables image pulls for the
missing fixture image. For each incident, compare the stored finding with
the request methods, paths, workload names and successful response counts.
Repeat scans inside the deduplication window. Fail on extra requests, a
missing incident, a successful Slack call during the outage or a failed
Slack call after recovery. Keep all receiver traffic on loopback.

## Parallel validation and scheduling

Option 48 isolates the three local suites. TEST-11 uses a synthetic legacy
queue in dry-run mode. The v1.0.1 tag predates the shared ledger. The
runner compares the saved scope, credential values and pending queue
across transitions and reports whether it had to restore reservations.
TEST-12 uses the existing two-node synthetic profile. Repeat it alone
when performance is in doubt. Detection latency includes processing
outside the watcher queue. TEST-13 reports the native Kubernetes version,
architecture and local image ID separately from executable cross-builds.

The [combined local run](../wiki/08-testing.md#one-command-for-local-tests)
starts TEST-12 alongside independent suites. Treat this as a regression
check. Repeat the soak alone before comparing measurements to limits.

Run [option 52](../wiki/14-scaling-production.md#local-mixed-workload)
separately for TEST-12. It measures watcher queue residence during
mixed workload activity and policy contention. Record the histogram
bound separately from incident detection latency. The project owner accepted
this profile for local TEST-12 sign-off on 2026-12-17. Staging uses its own
workloads and acceptance limits.

## TEST-14 runner budget and release checks

Reviewed 2026-12-17. Recommend keeping additional runs manual before each
release. [CI](../../.github/workflows/ci.yaml) already runs safety checks on
eligible pushes and pull requests after verification. The [scale workflow](../../.github/workflows/scale.yaml)
supports manual dispatch and selected changes on the verification branch.
Neither workflow has a timer.

### Measured locally

The 7 passing TestKindSafetyEvidence cases in `/tmp/auto-agent-e2e.log`
totalled 180.76 seconds. This excludes cluster setup, builds and teardown.
The TEST-12 suite in `/tmp/auto-agent-soak.log` took 1881 seconds
(31 minutes 21 seconds). These measurements cover different parts of
their runs. Hosted job durations and account billing remain unknown.

### Modelled additional runner minutes

Assume a 28-day window, no retries, a proposed safety timeout of 30
minutes and the configured scale timeout of 50 minutes. Each timed run
uses its entire allowance in this model. Existing CI and manual jobs are
excluded. These are planning estimates, not measured usage or charges.

| Cadence | Calculation | Extra minutes |
| --- | --- | --- |
| Manual before release | No timed jobs | 0 |
| Weekly scale only | 4 x 50 | 200 |
| Nightly safety and weekly scale | 28 x 30 + 4 x 50 | 1040 |

### Manual release procedure

The release maintainer runs `./run.sh 6` and then `./run.sh 49` alone
on the same candidate from the repository root. Record the revision,
platform, elapsed time, case results, cleanup and redacted log hashes
in the tracker. Check each safety scenario and the TEST-12 summary.
A synthetic pass leaves representative workload testing open.

Proposed retention is 14 days for redacted evidence. If results are missing
or fail, flag the release for the maintainer and repeat the affected run
after investigation. There is no automated missing-run alert. Before adding
a timer, confirm the owner, notification route and budget using complete
hosted job durations. Keep publishing jobs outside the schedule.
