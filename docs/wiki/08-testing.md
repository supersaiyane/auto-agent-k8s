# Testing Guide

## One command for local tests

From the repository root run the following command.

```bash
./run.sh 51
```

Use a checkout with the v1.0.1 tag, Go, Make, Python 3.9 or newer, Docker,
kind, kubectl, Helm, Node.js with WebSocket support and Chrome. Install
the pinned tools with `make tools` if `bin/tools/gremlins` is missing.
Allow registry access and leave the Mac lid open. Option 51 uses
`caffeinate -i` automatically when available.

The synthetic soak starts first and needs about 30 minutes plus setup.
The default limit is three concurrent jobs, which can use four kind nodes.
Reloader, Helm, raw YAML, safety, audit review, recovery, rollback, PVC,
notification delivery, wiki installs, upgrade and platform tests use
disposable clusters. The batch also runs Go race tests, coverage checks,
offline runner tests, dashboard tests and mutation tests. Mutation tests
work on a temporary source copy. Avoid editing the checkout or starting
other kind suites during the run.

Look for **Run directory** in the terminal. Each completed suite appends
a result, elapsed seconds and log path to `summary.txt` there. During
quiet periods the terminal lists running suites every 30 seconds.
For upgrade, load and platform details, open the nested run directory
printed in the corresponding log. A failed suite leaves the others
running. Any failure returns a nonzero exit. Share only redacted logs.

On a smaller host set `LOCAL_JOBS=2` or `LOCAL_JOBS=1` before the command.
Use [option 49](#parallel-validation) alone for performance comparisons.
Parallel load can distort measurements. This batch does not replace
pre-push lint and dependency checks, hosted CI, the staging pilot or
an unaided reader trial. It does not publish images or push commits.

For the separate [mixed workload check](14-scaling-production.md#local-mixed-workload),
run `./run.sh 52` alone. It needs a quiet host for queue measurements.

## Verify the installation guide

From the repository root, run `make test-wiki-lab` for the offline checks.
For the live test, use Bash, Make, Python 3.9 or later, Go, Docker, kind,
kubectl and Helm. Allow access to the registries for the build, kind node
and BusyBox images. Run the following in Bash so a failure reaches the shell.

```bash
set -o pipefail
./run.sh 50 2>&1 | tee /tmp/auto-agent-wiki.log
```

The runner builds one local image and uses a separate kind cluster for
each installation. It checks both agent roles, dry-run mode, a crash
incident and a simulated deletion. The pod must keep its UID and spec.
After teardown it checks the retained CRD and demo namespace. Helm also
leaves the release namespace. The runner removes each lab before moving on.

Look for all three lines, `PASS DOC-06 script`, `PASS DOC-06 manual` and
`PASS DOC-06 helm`. If a step fails, review the first error and check
`kind get clusters` for the printed lab name. If ownership is uncertain,
leave the cluster alone. The chart comes from this checkout. Signed release
validation and the [reader trial](20-contributing.md#first-time-reader-trial)
are separate checks.

## Approval recovery

Run `./run.sh 44` from the checkout with Docker, kind, kubectl, Make and Go.
The runner creates a temporary cluster and runs two local clients against it.
It transfers the Lease after a suspended Job is created. Check for one Job,
one reservation, one successful audit and a refused replay. The next two cases simulate a read timeout and a lost response. Expect one Job per case after recovery. A failed response can still mean that the Job exists. The final check forces two ConfigMap conflicts and verifies that a write succeeds only after the circuit breaker resets. The runner
removes its cluster on exit. Use `make test-safety` for offline checks.

## Failed rollout

Run `./run.sh 45` or `make e2e-rollback`. The temporary kind cluster must
be able to pull `busybox:1.36`. The test starts a healthy Deployment and
changes its image to a missing local image with pulls disabled. A read-only
identity should fail to roll it back. The test receiver runs locally.

Expect one escalation and one blocked retry. The authorized client then
restores revision 1. Check for `restored Deployment stable/1/1/1` and
cluster cleanup in the log.

## Notification outages

Run `./run.sh 47` or `make e2e-delivery` to check whether detection continues
during an outage. The runner creates stalled Deployments on disposable kind.
The test uses local HTTP servers for Slack, Alertmanager and GitHub Issues.
It needs no external accounts. The GitHub URL in the simulated error log
is routed to a local listener by the test client.

Expect HTTP 503 errors when all receivers are down. In the next case Slack
times out while alerts and tickets succeed. After recovery each receiver
accepts one notification for the new incident. Repeated scans must produce
no duplicates. This check covers new incidents after recovery. It makes no
claim about resending old messages or external service availability.

## Storage expansion approvals

Use `./run.sh 46` or `make e2e-pvc` to test an expansion request in a
disposable kind cluster. The runner creates unmounted claims and volumes.
It reloads each approval from a ConfigMap and checks that replay fails.

Only the approved example should change the request from 2Gi to 3Gi.
The request stays at 2Gi if the storage class is missing, disallows
expansion or loses expansion support after the proposal. A changed claim,
a smaller size and a rejected proposal must also leave the request alone.

The test volumes have no backing disks. Capacity stays at 2Gi. To verify
actual growth in staging, use an expandable storage driver and check both
the claim capacity and the free space inside a mounted test volume.

## Reloader checks

From the source checkout, run `./run.sh 41` for offline evidence checks,
cluster ownership tests and Go tests with the race detector. Requires Bash,
Make, Python 3 and the Go toolchain. Use `./run.sh 42` for the live suite.
This also needs Docker, kind, Helm, kubectl and access to build and test
images. It enables workload fixes only in a new disposable cluster.

```sh
make test-reloader
make e2e-reloader CASE=REL-01
make e2e-reloader
```

See [case names and expected outcomes](../../tasks/ISSUES.md#reloader-e2e-tests).
The default live runner stops at the first failure. The CI job
`e2e-reloader` runs all ten scenarios before image publication.
To reproduce the final three-case retry from 2026-12-17, use
`make e2e-reloader CASE=remaining`. It runs REL-10, REL-05 and
REL-06 in that order. A case failure leaves the command unsuccessful
while allowing later cases to run. Setup failures still abort the run.

The test chart sets the separate rollback scan interval to one hour to
isolate reloader behavior. For stalled rollouts, the runner waits for
a failed reload record and checks the corrected template annotation
and live environment of each consumer. This does not test automatic
rollback. Keep the production scan interval unchanged.

REL-06 checks takeover by a standby that saw the ConfigMap edit. In the
disposable cluster it records both ready controller identities, waits for
the Deployment to observe the new revision and marks the leader for
preferential removal during scale-down. It verifies the original standby
acquired the lease and restores two replicas. A newly started controller
taking over without prior knowledge of the edit is outside this test.

Inspect the failing case in isolation. A timeout or missing evidence is a failure. Use the default
cleanup for Secret rotation. The test values are synthetic. The alert
receiver for REL-10 runs inside the disposable cluster. No external webhook
is needed. The offline suite cannot establish live rollout behavior.

## Test Applications

### 3-App Suite (`deployment/test-apps/`)

| App | Namespace | Failures |
|-----|-----------|----------|
| payment-service | default | CrashLoop, OOM, ConfigError |
| order-service | test1 | Init failure, ImagePull, NotReady, 0 endpoints, failed Job |
| inventory-service | test2 | Pending, restart storm, stuck rollout (manual trigger) |

```bash
./deployment/test-apps/deploy-apps.sh    # deploy all
./deployment/test-apps/remove-apps.sh    # cleanup
```

### Chaos Suite (`deployment/test-apps/chaos-full.yaml`)

22 workloads in `chaos` namespace simulating all failure categories:
- 11 pod-level (CrashLoop, OOM, ImagePull, Config, Init, Pending, NotReady, RestartStorm, RunContainerError, ErrImageNeverPull, excluded)
- 5 workload-level (failed Job, CronJob, 0-endpoint Service, stuck rollout, paused deploy)
- 3 storage (PVC bad StorageClass, volume stuck, ResourceQuota)
- 2 networking (LoadBalancer pending, Ingress bad backend)
- 1 security (expired TLS cert)

### Automated Chaos Test

```bash
bash deployment/test-apps/chaos-test.sh
```

Runs its checks with PASS/FAIL/SKIP reporting:
- Checks that `chaos` is in the fix scope of the generated manifests
- Deploys all chaos workloads
- Waits for agent detection (with timeout per check)
- Verifies dashboard APIs have data
- Reports detection rate percentage

## Unit Tests

```bash
go test -race -count=1 ./...
```

Key test suites:
- `internal/ratelimit/`: Deduplicator, ActionLimiter, CircuitBreaker
- `internal/policy/`: LoadFromEnv, validation, defaults
- `internal/kube/`: helpers, scaler cooldown, pressure detection, integration tests with fake clientset
- `internal/events/`: Recorder ring buffer, persistence
- `internal/metrics/`: PromQL sanitization

## Integration Tests

Use `fake.NewSimpleClientset` for K8s API mocking:
- Scale-up with CPU above threshold
- HPA skip when HPA exists
- Max replicas cap
- Cooldown prevents re-scaling
- Scale-down gate logic
- CrashLoop pod deletion in fix mode
- Suggest mode skips deletion
- Rate limiting blocks action
- Dedup blocks repeat events
- Excluded annotation
- Disallowed namespace

## Practice a failure safely

Use a fresh [private lab](02-quickstart.md#private-lab) installed with the
deployment script or manual YAML from the same checkout. Use the same
Bash shell so the lab kubeconfig stays selected. This exercise targets
v1.1.0 behavior. It creates a deliberately failing standalone pod in
`test1`. No Deployment will recreate it after deletion.

### Preview a restart

```bash
test "$ctx" = "kind-${name:?Use the private lab shell}"
test "$KUBECONFIG" = "$lab/config"
test "$(kubectl config current-context)" = "$ctx"
test "$(kubectl -n auto-agent get cm auto-agent-config -o jsonpath='{.data.AUTO_MODE}')" = dry-run
kubectl -n test1 run preview-crash --image=busybox:1.36 --restart=Always -- sh -c 'exit 1'
kubectl -n test1 get pod preview-crash -o json > "$lab/before.json"
kubectl -n auto-agent port-forward svc/auto-agent 18080:8080 > "$lab/forward.log" 2>&1 &
forward_pid=$!
```

Check `cat "$lab/forward.log"` for a successful local listener before
signing in. In a private terminal, read the generated demo token below.
Do not paste it into logs, tickets or chat.

```bash
kubectl -n auto-agent get secret auto-agent-secrets -o go-template='{{index .data "DASHBOARD_TOKEN" | base64decode}}{{"\n"}}'
```

Open [the lab dashboard](http://localhost:18080) and select **test1**.
In **Events**, search for **preview-crash**. Wait for **CrashLoopBackOff**,
then inspect **Dry run** and **Audit** for the proposed deletion and the
simulated decision. If you see only a suggestion, inspect the effective
fix scope. If the image cannot be pulled, inspect the pod events and fix
registry access. Stop if there is an applied action.

### Prove the pod was left alone

After observing the decision, compare identity and desired configuration.
Kubernetes can restart a container inside the same pod. Its restart count
can increase while the pod ID and specification stay unchanged.

```bash
kubectl -n test1 get pod preview-crash -o json > "$lab/after.json"
python3 - "$lab/before.json" "$lab/after.json" <<'PY'
import json, sys
before, after = [json.load(open(path)) for path in sys.argv[1:]]
if before["metadata"]["uid"] != after["metadata"]["uid"] or before["spec"] != after["spec"]:
    raise SystemExit("STOP: pod replaced or modified")
print("Same pod UID and spec")
PY
```

Save the redacted audit result. Sign out, then clean up the fixture and
the port-forward started by this exercise.

```bash
kill "$forward_pid"
kubectl --context "$ctx" -n test1 delete pod preview-crash --wait --timeout=60s
```

Follow [lab cleanup](02-quickstart.md#upgrade-roll-back-or-remove).

### Compare a refusal with an allowed action

These source-checkout tests each own a fresh kind cluster. See the
[safety runner](../plans/PLAN-008-e2e-safety.md) for required tools.
Run `./run.sh 8` to verify that policy blocks deletion. Expect a blocked
audit and an unchanged pod. A missing finding is a failed check.

For a **separate supervised repair**, select `./run.sh 10` only when
you intend to allow deletion of the disposable fixture. Expect a success
audit and the pod to be absent. This proves deletion, not application
recovery. In a managed Deployment, verify the replacement becomes ready
and the service responds. Fix the underlying bug before retrying.

### Check scaling and audit redaction

Use `./run.sh 43` to [test HPA ownership and exported audit data](../plans/PLAN-008-e2e-safety.md#check-scaling-ownership-and-audit-exports)
on a fresh kind cluster. Look for both ISS-126 and ISS-127 results. The
runner removes the cluster by default.

### Choosing a menu command

Run `./run.sh --list` to inspect the current menu. **Local** checks like
`./run.sh 1` need no Docker. **kind** tests create temporary clusters and
need Docker. **Docker** builds an image. **Cluster** operations use the
current Kubernetes context and can change or delete resources. Avoid those
options for this exercise. **Publish** sends an image to a registry.

## Parallel validation

Run `./run.sh 48` from a source checkout with Git tag v1.0.1, Docker,
kind, kubectl, Helm, Python 3.9 or newer and Go. Allow enough resources
for four kind nodes. The runner builds one shared candidate image and
runs three suites concurrently in separate disposable clusters. The soak
alone takes about 30 minutes. Keep the machine awake and on power.

The runner prints a private directory under /tmp. Each suite writes a
separate log. Check summary.txt for results and resources.log for CPU
and memory samples. A failed suite leaves its siblings running. A
missing completion marker or cleanup error fails the suite. The runner
removes its clusters after the checks. Keep the logs for review.

To repeat just one suite, use the matching command from the checkout.

| Suite | Command | Evidence |
| --- | --- | --- |
| TEST-11 | `python3 -Bu scripts/e2e_parallel.py 11` | Helm upgrade, rollback, pending approvals, stale refusal and policy ledger recovery |
| TEST-12 | `python3 -Bu scripts/e2e_parallel.py 12` | Synthetic watcher load, failure recovery, reservation race and resource use |
| TEST-13 | `python3 -Bu scripts/e2e_parallel.py 13` | Clean install on the native node platform and Linux cross-builds |

Option 49 repeats TEST-12 by itself. On macOS, leave the lid open and run
`caffeinate -i ./run.sh 49` to prevent idle sleep. If a finding is missing,
the runner checks all available logs on the remaining watchers. A clock
gap over 10 seconds invalidates the run. A missing finding still fails.

Use `make test-parallel` to check the runner without Docker. A native
install verifies only the platform and image in that run. Repeat on
other target nodes before adding them to the compatibility matrix.
