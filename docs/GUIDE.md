# auto-agent-k8s: the complete guide

This guide covers installation, diagnosis, remediation and development on
`master`. The node remediation switch and policy startup checks require
the chart and binary from [PR #23](https://github.com/supersaiyane/auto-agent-k8s/pull/23)
or a later revision containing it.

**Read what you need:**

| You are | Read |
| --- | --- |
| New to Kubernetes or to this project | [1](#1-what-it-is-in-plain-words), [2](#2-concepts-you-need), [3](#3-try-it-locally-in-10-minutes) |
| Operating it on a cluster | [4](#4-deploy-to-a-real-cluster), [5](#5-configuration), [6](#6-the-dashboard), [7](#7-the-http-api), [8](#8-day-2-operations), [9](#9-troubleshooting) |
| Reviewing or extending it | [10](#10-architecture), [11](#11-security-model), [12](#12-developing) |

---

## 1. What it is, in plain words

Kubernetes runs your applications in **pods**. Pods fail: a program crashes
on start, an image name is wrong, a node runs out of memory. Normally a
person gets paged, looks at the pod, and runs a fix such as restarting it or
rolling back a bad release.

auto-agent-k8s is a program that runs inside your cluster and does that
first look for you. It:

1. **Watches** pods, workloads and nodes for known failure patterns.
2. **Explains** what it found: it collects logs and events, can ask an LLM
   for a diagnosis, and posts to Slack, Alertmanager or a ticket.
3. **Fixes** a small set of well understood problems, but **only if you
   allow it**. Out of the box it is in **dry-run**: it writes down what it
   *would* do without applying workload or node repairs. Lease renewal and
   agent settings can still involve Kubernetes writes.

The [safety guide](wiki/05-safety.md) explains which checks apply to
repairs, cleanup and node actions.

---

## 2. Concepts you need

| Term | Meaning here |
| --- | --- |
| **DaemonSet** | One copy of the agent runs on every node. Each copy watches the pods on its own node. |
| **Leader** | One copy is elected leader (a Kubernetes Lease named `auto-agent-leader`). Only the leader runs the cluster-wide checks, so they are not done N times. |
| **Mode** | How much the agent may do: `observe` (alert only), `suggest` (alert and say what it would do), `dry-run` (record the exact action it would take, the default), `fix` (take the action). |
| **Watch scope** | The namespaces the agent reads and reports on, dashboard included (`agent.watchNamespaces`; empty means every namespace except the system ones). |
| **Fix scope** | The namespaces the agent may act in today (`agent.fixNamespaces` at install, then the dashboard Settings tab), always inside the **fix ceiling** (`agent.fixCeiling`, where the chart grants writes). Outside it, fixes are only suggested (ADR-002). |
| **Gate** | The function every remediation goes through (`applyMutation` in `internal/kube/gate.go`). It checks the fix scope, mode, guardrails and the rate limit. |
| **Guardrails** | Quiet hours, blast radius (max distinct namespaces acted on per hour), circuit breaker (max actions per workload per hour), and CRD `requireApproval`. |
| **Detector** | A check for one failure pattern, for example CrashLoopBackOff or a stuck rollout. |
| **Remediation** | The fix for a detected problem, for example deleting a crashlooping pod so it restarts. |
| **AutoRemediationPolicy** | Optional custom resource to tune behaviour for workloads matching labels. See [8.5](#85-per-workload-policies-crd). |

---

## 3. Try it locally in 10 minutes

You need Docker, [kind](https://kind.sigs.k8s.io/), kubectl and Helm.

### Option A: the one-command demo

```bash
kind create cluster
./deployment/deploy.sh
./deployment/test-apps/deploy-apps.sh   # sample broken apps to watch it work
```

`deploy.sh` builds the image, loads it into kind, applies the manifests in
`deployment/` (namespace `auto-agent`, watch and fix scope `test1,test2,chaos`),
creates the Secret once with generated tokens and waits for the node agents
and the controller. It prints the dashboard address and the command that
reads the token. `deploy.sh --help` lists its flags; `teardown.sh` removes
only what it installed (see `docs/wiki/09-deployment.md`).

### Option B: Helm, the way you would on a real cluster

```bash
kind create cluster
docker build -t auto-agent:dev .
kind load docker-image auto-agent:dev

TOKEN=$(openssl rand -hex 32)
helm upgrade --install auto-agent charts/auto-agent -n auto-agent --create-namespace \
  --set image.repository=auto-agent --set image.tag=dev --set image.pullPolicy=Never \
  --set "agent.fixNamespaces={default}" \
  --set dashboard.token="$TOKEN"

kubectl -n auto-agent rollout status ds/auto-agent
```

Make something break and watch the agent notice:

```bash
kubectl run crasher --image=busybox:1.36 --restart=Always -- sh -c 'echo boom; exit 1'
kubectl -n auto-agent logs -l app=auto-agent -c agent -f | grep crasher
```

You should see `CrashLoopBackOff detected on default/crasher` within a
minute. The pod is **not** deleted, because the agent is in dry-run. See what
it would have done:

```bash
kubectl -n auto-agent port-forward svc/auto-agent 8080:8080 &
curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/dry-run
```

Open `http://localhost:8080` in a browser for the dashboard; paste the token
when asked.

Clean up: `kind delete cluster`.

### Option C: the automated end-to-end test

#### Isolated test clusters

**Use disposable clusters only.** All runners refuse an existing name and
use a temporary kubeconfig. The defaults are `auto-agent-e2e` for Helm,
`auto-agent-raw` for raw manifests and `auto-agent-safety` for the
[remediation safety matrix](plans/PLAN-008-e2e-safety.md). On exit the runner compares the cluster
CA with the one recorded at creation. If it cannot confirm a match, it
leaves the cluster alone and reports failure. Avoid concurrent reuse of a
name because the identity check and deletion are separate operations.

Use `KEEP=1` to retain a newly created cluster for inspection. The temporary
kubeconfig is still removed. Use `kind export kubeconfig --name NAME --kubeconfig FILE`
with a new private file to reconnect. Choose a fresh name for the next run.
Run `sh scripts/test-e2e-cluster.sh` to check ownership without Docker.

From the repository root, give each run a fresh name. The subshell leaves
your shell's `CLUSTER` setting unchanged.

```bash
(
  set -eu
  run_id=$(uuidgen | tr '[:upper:]' '[:lower:]')
  test -n "$run_id"
  CLUSTER="helm-$run_id" KEEP=0 MODE=dry-run make e2e
  CLUSTER="raw-$run_id" make e2e-raw
)
```

The Helm run checks that the agent detects a crashing pod without deleting
it, enforces API and namespace restrictions and preserves approvals through
leader changes. The raw run checks rollout, secret preservation, leader
election, forbidden reads and cleanup. Look for `e2e: PASS` and
`e2e-raw: PASS` in the respective logs.

---

## 4. Deploy to a real cluster

### 4.1 Before you install

1. Choose a test namespace. Namespaces in the fix ceiling must exist
   before installation so Helm can create the write Roles.
2. **Create a dashboard token** and store it safely:
   `openssl rand -hex 32`. Without it the dashboard API returns 503.
3. **Decide where Prometheus lives.** The NetworkPolicy only lets the
   namespaces in `networkPolicy.allowFromNamespaces` (default `monitoring`)
   reach port 8080. Add your ingress controller's namespace too if Slack
   callbacks come in through it.
4. Select a verified image built from the same revision as your chart.
   The source chart defaults to `1.2.0`. Prefer the
   [release archive and verification steps](releases/v1.2.0.md)
   for the signed digest. Check the platform before installing.
   Pin the registry digest in `image.digest`. It overrides `image.tag`.
   If the image job failed, do not assume `latest` contains this revision.

For the shared hourly budget, install the updated chart and an image built
from the same source. The historical digest for `d944363` predates ISS-113. Keep all
agents in dry-run during the upgrade. Previous in-memory counters cannot be
imported. Allow a full policy window after the last old writer stops before
enabling fixes if prior attempts must count toward the cap.

For pushes using the updated workflow, look for the `chart-<commit>`
artifact on the matching successful Actions run. The packaged chart pins
both agent containers to the pushed digest. Verify the signature, check
both rendered image references and use the packaged chart path instead
of the source directory. Inherited Helm values or an explicit digest
can override defaults. Check the deployed pod image IDs after rollout.

### 4.2 Install in dry-run (always start here)

Write your settings in a values file rather than on the command line:

```yaml
# my-values.yaml (private). Replace both placeholders before installing.
image:
  repository: ghcr.io/supersaiyane/auto-agent-k8s
  digest: "sha256:<verified-manifest-digest>"
agent:
  nodeRemediation: false
  mode: dry-run
  watchNamespaces: ["payments"]
  fixNamespaces: ["payments"]
dashboard:
  token: "<from your secret store>"
networkPolicy:
  allowFromNamespaces: ["monitoring", "ingress-nginx"]

```

```bash
helm upgrade --install auto-agent charts/auto-agent -n auto-agent --create-namespace -f my-values.yaml
kubectl -n auto-agent rollout status ds/auto-agent
kubectl -n auto-agent rollout status deployment/auto-agent-controller
```

Secrets (`dashboard.token`, `slack.webhookUrl`, `slack.signingSecret`) end
up in the `auto-agent-secrets` Secret. In production, manage that Secret with
External Secrets or Sealed Secrets and keep the values out of Git.

### 4.3 Watch it for a while

Let it run in dry-run for a few days. Check:

- **What it would do:** dashboard Report and Actions tabs, or
  `GET /api/dry-run`.
- **That nothing is blocked by RBAC:**
  `auto_agent_api_errors_total{reason="forbidden"}` should stay at 0. A
  forbidden read also logs one warning naming the resource.
- **That alerts reach you:** Slack / Alertmanager.

### 4.4 Turn on fixing

Review `/api/status` and the saved fix scope first. A previous dashboard
selection can override the initial Helm list. Keep the pilot supervised.
Check each proposed target against its current state and watch for multiple
agents acting on the same policy.

```bash
helm upgrade auto-agent charts/auto-agent -n auto-agent -f my-values.yaml --set agent.mode=fix
```

Keep `agent.nodeRemediation=false` for workload-only repairs. Enabling
node remediation requires a Helm upgrade to change the DaemonSet and
RBAC. The Settings tab cannot grant it. A node cordon can prevent new
pods from scheduling there even when their namespaces are outside the fix
scope.

To pause new repairs, change the mode and verify that agents have reloaded it.

```bash
kubectl -n auto-agent patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"dry-run"}}'
```

Also update the Helm values used for the next rollout. A mode change does
not reverse completed repairs or recall API requests already submitted.

### 4.5 Upgrade and uninstall

Before upgrading, disabling node remediation or uninstalling, record the
current images and check for nodes marked by the agent.

```bash
kubectl -n auto-agent get deployment/auto-agent-controller daemonset/auto-agent \
  -o custom-columns='NAME:.metadata.name,IMAGE:.spec.template.spec.containers[*].image'
kubectl get nodes -o go-template='{{range .items}}{{$node := .metadata.name}}{{with .metadata.annotations}}{{if eq (index . "auto-agent.io/cordoned") "true"}}{{$node}}{{"\n"}}{{end}}{{end}}{{end}}'
```

For each marked node, inspect `kubectl describe node NODE_NAME`. Check
pressure conditions and any operator maintenance before restoring scheduling.
An agent with node remediation disabled cannot uncordon a node. A missing
marker does not mean a manually cordoned node is safe to uncordon.

Before changing versions, pause repairs and record pending approval IDs,
target UIDs and policy counters. Keep a private backup of the approval
store, policy ledger, scope and Secrets. Record the chart revision and
image digest. Keep tokens and raw backups out of test reports.

For an upgrade, preserve your existing settings and secrets in the private
values file. Set the verified digest and start in dry-run.

```bash
helm upgrade auto-agent charts/auto-agent -n auto-agent -f my-values.yaml \
  --set agent.mode=dry-run --set agent.nodeRemediation=false --wait
kubectl -n auto-agent get deployment/auto-agent-controller daemonset/auto-agent \
  -o custom-columns='NAME:.metadata.name,IMAGE:.spec.template.spec.containers[*].image'
```

Confirm both images match the chosen digest. Check the effective mode and
scope again. If either differs from the plan, keep repairs paused and
inspect the ConfigMap, saved scope and release values.

The 2026-12-17 kind test confirmed that rolling back to v1.0.1 can remove the shared budget ConfigMap. Back up reservations before rollback. After returning to a compatible version, verify the ledger against the backup before enabling repairs.

If the new version cannot read the queue or ledger, keep repairs paused.
Preserve the failed state for diagnosis. Deploy the last compatible chart
and verified digest with dry-run enforced and node remediation disabled.
A Helm rollback can restore old repair settings. Inspect them first.
If the store needs recovery, stop its writers and reconcile the backup
against actions recorded since the snapshot. Never clear the ledger to
bypass a read error. If the action history is uncertain, wait for the full
policy window to expire before considering repairs.

Check authentication, scope and counters again. Discard stale approvals
and request fresh proposals for replaced targets. Keep repairs paused if
you cannot account for a pending action.

To remove the release, use `helm uninstall auto-agent -n auto-agent`.
Uninstall can leave the leader Lease and cordoned nodes behind.

---

## 5. Configuration

The [configuration reference](CONFIGURATION.md) maps environment variables
to Helm values and defaults. The mode reloads from `auto-agent-config`.
Node remediation is supplied directly to the DaemonSet at startup.

### 5.1 Core

| Value | Default | What it does |
| --- | --- | --- |
| `agent.mode` | `dry-run` | `observe`, `suggest`, `dry-run` or `fix` |
| `agent.nodeRemediation` | `false` | Allow node cordon, uncordon and pressure eviction. Requires Helm rollout and matching RBAC |
| `agent.watchNamespaces` | `[]` (every non-system namespace) | Namespaces to read and report on |
| `agent.fixNamespaces` | `[]` (nowhere) | Namespaces to act in at install; each must exist |
| `agent.fixCeiling` | `[]` (same as `fixNamespaces`) | Where write Roles exist, so the most the dashboard can enable |
| `rbac.fixAnywhere` | `false` | One write ClusterRole; a leaked token can then disrupt any namespace |
| `agent.excludedAnnotation` | `auto-agent.io/disable` | Put this annotation on a pod to make the agent ignore it |
| `agent.maxActionsPer10m` | `10` | Per-process fix limit |
| `agent.dedupTtlSeconds` | `300` | Same problem on the same workload is reported once per window |
| `namespace` | empty: the release namespace (`helm -n auto-agent`) | Where the agent itself runs; never watched |

### 5.2 Guardrails

Rate, circuit breaker and blast radius counters reset on process restart.
The [shared policy budget](adr/ADR-004-policy-budgets.md) survives leader
changes and restarts while the agent namespace retains `auto-agent-budgets`.
The gate reserves a slot before dispatch, including for attempts that fail
or time out. Keep clocks synchronized. If reservations fail, check the
ConfigMap and both service accounts' get and patch permissions. Clearing
the data resets the allowance.

| Value | Default | What it does |
| --- | --- | --- |
| `guardrails.blastRadiusMaxNamespaces` | `5` | Max distinct namespaces acted on per hour |
| `guardrails.housekeepingMaxPer10m` | `10` | Cleanup actions (evicted pods, old failed jobs) per 10 minutes; their own budget, so cleanup never uses up the blast radius or rate limit that fixes need |
| `guardrails.circuitBreakerThreshold` | `5` | Max actions per workload per hour before the breaker trips |
| `guardrails.quietHours` | empty | UTC windows with no actions, e.g. `02:00-06:00,22:00-23:00` |

**Before approval**, compare the live target, labels and desired value with
the proposal. Reject it if the object has changed or been recreated.
The [approval checks](wiki/05-safety.md#reviewing-a-queued-fix) reject
replaced targets and re-evaluate selectors. If the change is blocked,
review a fresh proposal. An approved decision with a blocked result
does not mean the repair ran.

**Approve to fix (R3).** Set `approvals.groups` (for example
`["slack:U123ABC"]`) and `slack.signingSecret`, and a finding with an R3 fix
queues the exact change with Approve and Reject buttons in Slack. It is
submitted at most once through the gate, only in fix mode and inside the fix
scope; an unapproved change expires after `approvals.ttl` (`30m`). The queue
is stored in the `auto-agent-approvals` ConfigMap in the agent's namespace
(ADR-003), so a restart, an upgrade or a change of leader keeps every pending
approval; `kubectl get configmap auto-agent-approvals -n <agent namespace>
-o jsonpath='{.data.queue\.json}'` shows it. If the agent cannot store a
change, it does not queue it, and the finding says so; an approval is stored
as approved before it is applied, so it is never applied twice.

### 5.3 Scaling

| Value | Default | What it does |
| --- | --- | --- |
| `agent.cpuThreshold` | `0.8` | Average CPU utilisation above which to scale up |
| `agent.maxScaleStep` | `2` | Replicas added per scale-up |
| `agent.minReplicas` / `maxReplicas` | `1` / `50` | Floor and cap |
| `agent.cooldownUp` / `cooldownDown` | `2m` / `10m` | Minimum time between scale events |
| `agent.hpaCoexistence` | `true` | Skip deployments that already have an HPA |
| `metricsProvider.type` | `prometheus` | `prometheus` or `metrics-server` |
| `metricsProvider.prometheusUrl` | in-cluster default | Where to query CPU |

Scale-down happens when average CPU utilisation is below 0.3.

### 5.4 Notifications and integrations

Four detectors read Prometheus and stay silent without it (no alert, no
error): CPU throttling, claims almost full, etcd health and deprecated API
use. They need `metrics.type: prometheus` and a Prometheus that scrapes the
kubelet (cAdvisor and volume stats), plus etcd and the API server for the
last two; managed control planes usually expose neither, which is fine.
The full list of detectors, with their rung and test, is in
`docs/wiki/23-feature-status.md`.

| Value | Default | What it does |
| --- | --- | --- |
| `slack.webhookUrl` | empty | Incident messages |
| `slack.signingSecret` | empty | Required for the Slack callback endpoint (it is rejected without it) |
| `llm.enabled`, `llm.apiUrl`, `llm.model` | off | LLM diagnosis in alerts; prompts are redacted |
| `tickets.enabled`, `tickets.provider` (`github` / `jira`) | off | Create or update a ticket per incident |
| `gitops.provider`, `gitops.repo`, `gitops.valuesFile` | github | Where OOM memory-bump PRs go |
| `alertmanager.url` | empty | Send structured alerts to Alertmanager |
| `logs.store` | `efs` | `efs` (host directory), `s3` or `none` for log bundles |
| `logs.efs.path` | `/var/log/auto-agent` | Host directory for log bundles and the audit log |

Tokens for GitHub, GitLab, Jira and the LLM go in the Secret
(`GIT_TOKEN`, `GITHUB_TOKEN`, `JIRA_TOKEN`, `JIRA_EMAIL`, `LLM_API_KEY`).

Every setting the chart writes is read (ISS-012, closed 2026-10-11).
Two of them change behaviour sharply and are off by default, with a
startup warning: `gitops.mode: live` commits OOM fixes to the branch with
no pull request (through the mutation gate), and `images.mirror` makes the
admission webhook rewrite allowlisted images as pods are created. See
docs/CONFIGURATION.md for both.

### 5.5 Security and RBAC

| Value | Default | What it does |
| --- | --- | --- |
| `dashboard.token` | empty | Bearer token for `/api/`; empty means the API returns 503 |
| `networkPolicy.enabled` | `true` | Restrict who can reach port 8080 |
| `networkPolicy.allowFromNamespaces` | `["monitoring"]` | Namespaces allowed in |
| `rbac.readTLSSecrets` | `false` | Grants secret list in allowlisted namespaces and turns on the certificate expiry check |
| `leaderElection.namespace` | empty: the agent's namespace | Where the leader Lease lives (the Role follows it) |
| `webhook.enabled` | `false` | Admission webhook that rejects workloads without limits or probes |

### 5.6 Timing (advanced)

`loops.scaleInterval` (30s), `loops.jobInterval` (2m, workload checks),
`loops.quotaInterval` (5m, storage, network, security checks),
`loops.healthInterval` (3m, self check). Scale-up can also require PromQL
gates (`scalingGates.*`); see [CONFIGURATION.md](CONFIGURATION.md#scaling).

---

## 6. The dashboard

### 6.1 Open it

```bash
kubectl -n auto-agent port-forward svc/auto-agent 8080:8080
```

Open `http://localhost:8080` and sign in with the dashboard token. It stays in
that browser tab only; **Sign out** forgets it, and a refused token brings the
sign-in form back. Requests go to the controllers (ADR-001), so every refresh
shows the same, cluster-wide view.

With `deploy.sh` (local demo) the script starts that port-forward for you and
prints the command to read the generated token.

### 6.2 Tabs

| Tab | What you see |
| --- | --- |
| **Events** | Every finding and action, newest first, with its fix-ladder rung (R0 to R4) |
| **Audit** | Every decision of the mutation gate, from every node: applied, simulated, suggested, blocked or failed |
| **Dry run** | What the agent would have done in dry-run mode, on every node |
| **Fixes** | Actions taken and whether the workload recovered (verified, verifying, not fixed) |
| **Compliance** | Incidents, remediation rate, blocked actions and mean time to recover over 7, 30 or 90 days |
| **Deploys** | Rollouts the leader recorded: revision, image, replicas |
| **Baselines** | Learned normal CPU, restarts and replicas per workload, when learning mode is on |
| **K8s events** | Kubernetes events in watched namespaces |
| **Charts** | Events by type, remediation, pod sizing, top reasons, cost by namespace |
| **Report** | Incidents by service and by reason; rows open the matching events |
| **Cluster** | Watched namespaces: pods, deployments, services, jobs; rows open a namespace |
| **Nodes** | Nodes, conditions, and pod counts from watched namespaces (system pods are not read) |
| **Cost** | Estimated cost per node and workload; node utilisation counts watched pods only |
| **Resources** | Requests, limits and right-sizing per watched namespace |
| **Terminal** | A read-only kubectl: `get`, `describe`, `logs`, `version`, `help` |
| **Settings** | The watch scope, fix ceiling and fix scope, each with what it does, how it works and why it exists; one checkbox per watched namespace to change where the agent may fix (see 6.4) |

The **Namespace** selector in the top bar ("All namespaces" or one) filters
every tab. It only changes what the page shows, never what the agent does;
Nodes are not namespaced and are not filtered. The toolbar filters list views
by severity, gate result and free text. The top bar also shows version, mode,
a red **fix anywhere** badge when `rbac.fixAnywhere` is on, leader or
standby, the refresh rate (5s, 15s, 60s or paused) and **Refresh now**. Each tab has its own link
(`#audit`, `#compliance`, ...), and the tabs work with the arrow keys.

The page loads no inline script or style, so the server's
Content-Security-Policy forbids both; every value from the API is escaped
before it is shown. `make ui-test` opens every tab in headless Chrome and
fails on any console error, policy violation or injected markup.

### 6.3 The Terminal tab

A read-only kubectl (PLAN-003), with the full width of the tab. The list of
what it can run, what it never will and why is under Settings, "Terminal
commands"; it and `help` come from the server's command table
(`/api/kubectl/help`), the same table that decides what runs, so they cannot
drift. Click a command there to open it in the Terminal.

**Reads**

| Command | What it shows |
| --- | --- |
| `get <kind> [name]` with `-n <ns>`, `-A`, `-l <selector>`, `--field-selector <selector>`, `-o wide` | pods, deployments, statefulsets, daemonsets, replicasets, jobs, cronjobs, services, endpointslices, ingresses, networkpolicies, hpa, pdb, pvc, resourcequotas, configmaps (key count only), events, autoremediationpolicies, nodes, namespaces |
| `describe <kind> <name>` | pod, deployment, statefulset, job, service, pvc, hpa, ingress, node, with their events |
| `logs <pod> \| deploy/<name>` with `-c`, `--tail`, `--previous`, `--since` | container logs; `deploy/<name>` picks a running pod of the Deployment |
| `events --for <kind>/<name>` | events for one object, newest last |
| `rollout status`, `rollout history` with `deploy/<name>` or `sts/<name>` | rollout progress, and revisions with their images |
| `auth can-i <verb> <resource>` | what the agent itself may do (a SelfSubjectAccessReview: a question, nothing is stored) |
| `version`, `help` | the API server version; the full list |

**About the agent**

| Command | What it shows |
| --- | --- |
| `agent scope` | watch scope, fix scope (and where it came from), fix ceiling, mode |
| `agent why <pod>` | every finding, gate decision and fix the agent recorded for one pod |
| `agent gate` | for the namespace, check by check, whether a fix would pass now; nothing is spent |
| `agent status` | version, role, pod, leader, mode |

**Never added**, and why:

- `delete`, `apply`, `create`, `replace`, `edit`, `patch`, `scale`, `label`,
  `annotate`, `taint`, `set`, `cordon`, `uncordon`, `drain`, `rollout
  restart`, `rollout undo`, `rollout pause`, `rollout resume`: writes would
  bypass the mutation gate, its guardrails and its audit trail.
- `exec`, `attach`, `cp`, `debug`, `port-forward`, `proxy`, `run`: shell or
  network access into workloads for anyone holding the dashboard token.
- `get secrets`, `describe secret`, ConfigMap values: credentials.

Namespaced reads stay inside the watch scope; `-A` means every watched
namespace. Every output is redacted, so tokens, keys and IP addresses
appear as placeholders such as `[ipv4]`.

### 6.4 The Settings tab: where the agent may fix

The agent reads every watched namespace but changes things only in the fix
scope (ADR-002). The tab lists every watched namespace with a checkbox:

- **Ticked**: the agent may act there (in `fix` mode; other modes still only
  suggest or simulate).
- **Unticked**: the agent reports and suggests fixes, and never acts.
- **Greyed out**: outside the fix ceiling. The chart granted no write
  permissions there, so this page cannot enable it; add the namespace to
  `agent.fixCeiling` and run `helm upgrade` first.

A change goes through **Review change**, which shows the fix scope before and
after. Each namespace being enabled must be typed again before **Apply**
works; narrowing needs no typing. The choice is stored in the
`auto-agent-scope` ConfigMap in the agent's namespace, which Helm does not
manage, so a `helm upgrade` never undoes it. Every controller and node agent
applies it within seconds; until an agent has read it after a restart, that
agent fixes nowhere. **Return to the Helm values** clears the choice, after
its own confirmation, and `agent.fixNamespaces` applies again. Every change
and every refused attempt is an audit event (Audit tab).

Named approvers (PLAN-002 phase 15) gate R3 approvals only: anyone with the
dashboard token can change the fix scope; the tab says so. With `rbac.fixAnywhere` the
tab can enable any non-system namespace and shows a warning: a leaked token
could then disrupt any namespace.

---

## 7. The HTTP API

Every `/api/` call needs `Authorization: Bearer <token>`. Port 8080.

| Endpoint | Returns |
| --- | --- |
| `GET /api/status` | Version, live mode, leader, node, fix scope, fix-anywhere |
| `GET /api/scope` | Watched namespaces, each with whether fixing may be enabled and whether it is on; Helm list; dashboard choice |
| `PUT /api/scope` | Body `{"fixNamespaces": [...], "confirm": [...]}`: sets the fix scope; each namespace being enabled must be repeated in `confirm`; refused outside the ceiling; audited |
| `GET /api/reloads` | Config reloads in watched namespaces: object, changed key names, each workload's outcome |
| `DELETE /api/scope` | Clears the dashboard choice; `agent.fixNamespaces` applies again; audited |
| `GET /api/events?limit=200&type=incident` | Recorded incidents and actions |
| `GET /api/stats` | Counters for the overview |
| `GET /api/fixes` | Actions and whether recovery was verified |
| `GET /api/dry-run` | What the agent would have done |
| `GET /api/cluster` | Per-namespace overview (watched namespaces) |
| `GET /api/namespace/<ns>` | Detail of one watched namespace (403 otherwise) |
| `GET /api/nodes` | Nodes |
| `GET /api/k8s-events?namespace=<ns>` | Kubernetes events (watched namespaces) |
| `GET /api/resources`, `GET /api/resources/<ns>` | Resource usage |
| `GET /api/cost` | Cost estimate |
| `GET /api/compliance`, `/api/baselines`, `/api/deploys` | Compliance checks, learned baselines, recent deploys |
| `POST /api/kubectl` `{"command":"get pods -n default"}` | Terminal output |
| `POST /api/slack/actions` | Slack callback (Slack signature, not the token) |

No token: 401. No token configured on the server: 503.

```bash
curl -s -H "Authorization: Bearer $TOKEN" localhost:8080/api/status
curl -s -H "Authorization: Bearer $TOKEN" -X POST -d '{"command":"get pods -n default"}' localhost:8080/api/kubectl
```

`/healthz`, `/readyz` and `/metrics` need no token.

### 7.1 Metrics

`GET /metrics` (Prometheus format):

| Metric | Meaning |
| --- | --- |
| `auto_agent_incidents_total` | Problems detected, by reason and namespace (the workload is on each event) |
| `auto_agent_actions_total` | Actions applied, by type |
| `auto_agent_rate_limited_total` | Actions refused by the rate limiter |
| `auto_agent_dedup_skipped_total` | Duplicate reports suppressed |
| `auto_agent_handler_errors_total` | Handler failures, by handler and error type (`prometheus` means a detector's PromQL query failed) |
| `auto_agent_evictions_blocked_total` | Node-pressure evictions a PodDisruptionBudget refused, by namespace |
| `auto_agent_api_errors_total` | Failed API reads, by resource and reason (`forbidden` means RBAC is missing a grant) |
| `auto_agent_scaling_decisions_total` | Scale up / down decisions |
| `auto_agent_anomalies_detected_total` | CPU anomalies |
| `auto_agent_llm_requests_total` | LLM calls |
| `auto_agent_info` | Version and mode |

---

## 8. Day-2 operations

### 8.1 Change the mode without a restart

```bash
kubectl -n auto-agent patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"dry-run"}}'
```

Takes effect within seconds; an invalid value is ignored with a warning and
the old mode stays.

### 8.2 Exclude one workload

Annotate its pods (in the Deployment's pod template):

```yaml
metadata:
  annotations:
    auto-agent.io/disable: "true"
```

### 8.3 Pause during a maintenance window

Set `guardrails.quietHours` (section 5.2), or switch to `dry-run` (8.1) and back.

### 8.4 Read the audit trail

Every action, blocked action and failure is written to
`/var/log/auto-agent/audit.jsonl` on the node (host path `logs.efs.path`), and
shows in the dashboard Events tab.

### 8.5 Per-workload policies (CRD)

```yaml
apiVersion: autoagent.io/v1alpha1
kind: AutoRemediationPolicy
metadata:
  name: payments-api
  namespace: payments
spec:
  targetSelector:
    matchLabels:
      app: api
  actions:
    bumpMemoryPercent: 30          # OOM memory-bump PRs raise memory by 30 percent
    scale:
      enabled: true
      maxReplicas: 20              # overrides agent.maxReplicas for these pods
  safety:
    requireApproval: true          # block every automated action for these pods
  escalation:
    runbookURL: https://wiki.example.com/runbooks/payments-api
  anomalies:
    - name: high_error_rate
      promql: 'rate(http_errors_total{app="api"}[5m])'
      zscoreThreshold: 2.0
      minSamples: 12
```

Every field takes effect (ISS-037, 2026-10-08). The first policy whose
`targetSelector` matches a workload's pod labels applies:

| Field | Effect |
| --- | --- |
| `actions.bumpMemoryPercent` | OOM memory-bump pull requests raise memory by this percent |
| `actions.restartStuckPods` | `false` refuses pod restarts (`delete_pod`) through the gate; unset allows them |
| `actions.scale.enabled` | Turns on the `scale.*` fields below |
| `scale.maxReplicas`, `scale.minReplicas`, `scale.step` | The scaler's ceiling, floor and step; a minimum above the maximum is ignored |
| `scale.allowHPAOverride` | The scaler acts even where an HPA exists. The HPA will set replicas back on its next sync, so use it only while an HPA is being retired |
| `safety.requireApproval` | Refuses every automated action for these pods. Fixes wait for the initial policy list. For overlapping selectors, policies requiring approval come first, then name in ascending order. Only the first matching policy applies. |
| `safety.cooldown` | Replaces both scaler cooldowns |
| `safety.maxActionsPerHour` | Rolling hour of reserved attempts shared across agents for the matching policy |
| `escalation.runbookURL` | Added to anomaly alerts |
| `escalation.slackChannel` | Pod incident messages go to this channel's webhook (`slack.channelWebhooks`); unlisted channels use the default |
| `escalation.ticketing` | Adds its assignees and labels to tickets; its provider and project are used when the agent has credentials for that provider |
| `anomalies` | Prometheus z-score rules |

Dry-run copies the live local counters, models successive attempts and
reads current shared reservations without writing. Each agent simulates
independently. Restarting or processing an action outside dry-run resets
its simulation. Cleanup uses its own limiter and bypasses the breaker and
blast radius. The terminal command `agent gate` lists relevant namespace
policies without choosing a workload.

### 8.6 Add a namespace

It is watched as soon as it exists. To let the agent act there, add it to
`agent.fixNamespaces` (or to `agent.fixCeiling` and enable it from the
Settings tab later) and `helm upgrade`. The upgrade creates its write Role.

### 8.7 Config reload

When a ConfigMap changes, the controller finds the Deployments,
StatefulSets, DaemonSets, CronJobs and, where Argo Rollouts is installed,
Rollouts in that namespace that use a changed key, and restarts them one at
a time through the mutation gate, so the mode, the fix scope and every
guardrail apply. A Rollout restarts as a rollout of its own, canary steps
included; one paused for promotion counts as handed to Argo, and one that
points at a Deployment (`workloadRef`) restarts through that Deployment. With the default `dry-run` it only
records what it would restart (Reloads tab, Dry run tab).

- **Key level.** A workload that reads one key through an env var `valueFrom` restarts
  only when that key changes; `envFrom` and whole-object volumes restart on
  any key.
- **Only when needed** (`reload.reloadOn: auto`). A plain volume mount is
  updated in place by the kubelet, so it is not restarted; env vars,
  `envFrom` and `subPath` mounts are. Set `always` to restart anyway.
- **One rollout per burst.** Edits within `reload.debounce` (10s) give one
  restart per object. Concurrent edits in the namespace can delay dispatch
  by up to one additional window. When both queues reach the same workload
  together, one patch carries both hashes. Each source has its own record.
- **One workload at a time.** The next waits until the previous is healthy.
  If one does not become healthy, the rest are skipped, that version is not
  pushed to it again, a `ConfigReloadFailed` finding is raised, and a
  stalled Deployment is rolled back by the stuck rollout check.
- **Leader changes during a ConfigMap rollout.** A standby that observed
  the edit keeps its version and changed key names for up to ten minutes
  after debounce. It can resume at a Deployment still rolling out if its
  source version, hash and references match. It waits for readiness before
  proceeding. This recovery path does not cover Secrets, a simultaneous
  controller restart or an already completed rollout. Check each consumer
  after failover and review any that still need a restart.
- **CronJobs** get the change in their job template, so the next run uses
  it; no extra run is started.
- **Annotations.** Stakater Reloader's annotations work as they are
  (`reloader.stakater.com/auto`, `configmap.reloader.stakater.com/reload`,
  `secret.reloader.stakater.com/reload`, `reloader.stakater.com/search` with
  `reloader.stakater.com/match`, `reloader.stakater.com/ignore`), and so do
  `auto-agent.io/reload: "false"`, `auto-agent.io/reload-configmaps`,
  `auto-agent.io/reload-secrets` and `auto-agent.io/reload-on`. A workload
  that names an object in a reload list restarts on any change to it, used
  or not.

The restart sets one pod template annotation per object,
`auto-agent.io/reload-<id>`, holding a hash of the keys the workload uses,
so the same version is never restarted twice.

### 8.8 Reloading on Secret changes

**Off by default** (`reload.secrets: false`, owner decision 2026-10-07):
watching Secrets is a sensitive grant, and most teams restart on a Secret
rotation through their own pipeline.

To turn it on:

```bash
helm upgrade auto-agent charts/auto-agent -n auto-agent --reuse-values --set reload.secrets=true
```

- **What it adds.** Secret `list` and `watch`, only inside the fix ceiling
  (the write Roles, or the fix-anywhere ClusterRole), because only there can
  a reload act. Nothing outside the ceiling is read.
- **What is kept.** Key names and a SHA-256 prefix of the keys a workload
  uses. Values stay in the informer's memory and never appear in a log line,
  a Slack message, an event or the Reloads tab; a test captures all four
  and fails on any value (`TestReload_SecretValuesNeverLeak`).
- **Scope it.** Annotate a Secret with `auto-agent.io/reload: "false"` (or
  `reloader.stakater.com/ignore: "true"`) to never reload for it, or give a
  workload `reloader.stakater.com/search: "true"` so only Secrets annotated
  `reloader.stakater.com/match: "true"` count.
- **Test it in dry-run.** With `agent.mode: dry-run`, change a Secret a
  workload uses and open the Reloads tab: it shows the key names and
  "simulated"; no pod restarts.
- **Turn it off.** `--set reload.secrets=false` removes the grant at the
  next upgrade, and the agent stops watching Secrets on restart.

### 8.9 Network checks

Pod readiness says nothing about whether a node can resolve names or reach
a Service. Phase 14 of PLAN-002 adds checks that do:

- **From every node** (node agents, `probes.*`): resolving
  `kubernetes.default.svc.<domain>` (DNSResolutionFailed, DNSSlow), an
  optional external name (upstream DNS), and opt-in dials of Services with
  ready endpoints (ServiceUnreachable, which points at kube-proxy or the CNI
  on that node) and of an egress address (EgressBlocked). A probe is
  reported after two failures in a row.
- **From the leader**: pods that cannot get a sandbox or network, grouped
  per node (PodSandboxFailed); kube-proxy and CNI pods down (NetworkPodDown,
  only where `kube-system` is watched); Services whose port no NetworkPolicy
  allows in (NetworkPolicyBlocksService); conntrack nearly full and CoreDNS
  SERVFAIL rate and p99 latency (with Prometheus); Ingress TLS secrets that
  do not exist (with `rbac.readTLSSecrets`, inside the fix ceiling).

The NetworkPolicy check is static: a rule that allows the port from some
source counts as allowed, because which client should reach the Service is
intent the agent cannot know.

---

## 9. Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `helm install` fails: namespace not found | Every namespace in `agent.fixCeiling` (or `agent.fixNamespaces`) must exist first; create it |
| A setting seems to have no effect | Run `auto-agent check-config` in the pod: it prints every setting the agent reads (secrets redacted) and names any key it does not read, such as a misspelling. The agent also logs `config: X is set but the agent does not read it` at start |
| Dashboard panels are empty | Wrong or missing token. Reload the tab to re-enter it; check `curl /api/status` returns 200 |
| `/api/...` returns 503 | `dashboard.token` is not set |
| Problems detected but nothing is fixed | Check the mode (`/api/status`) and the fix scope (Settings tab): outside it fixes are only suggested. In `fix`, look for `gate: BLOCKED` in the logs: quiet hours, blast radius, circuit breaker or `requireApproval` stopped it, or `RATE LIMITED` |
| Node pressure ignored | Check `agent.nodeRemediation` (off by default). Before disabling or upgrading, check for agent-cordoned nodes and plan manual recovery. Cordoning affects scheduling across namespaces. Node actions are taken only by the agent pod on that node; check it runs there (`kubectl -n auto-agent get pods -o wide`) and that `NODE_NAME` is set |
| `auto_agent_api_errors_total{reason="forbidden"}` rising | The chart is missing a grant for that resource. The warning log names it. Please open an issue; `TestRBAC_ChartMatchesCode` should have caught it |
| Kubectl panel says "outside the watch scope" | Expected for namespaces outside `agent.watchNamespaces`, the system namespaces and the agent's own; `-A` is not supported yet (PLAN-003) |
| Slack buttons answer "no action was taken" | Buttons are not wired yet (ISS-012) |
| No leader | Look for `acquired leader lease` in the logs and check the Lease in `leaderElection.namespace` |

Useful commands:

```bash
kubectl -n auto-agent exec deploy/auto-agent-controller -c agent -- /auto-agent check-config
kubectl -n auto-agent exec deploy/auto-agent-controller -c agent -- /auto-agent version
```

Outside a cluster the agent uses your kubeconfig (`KUBECONFIG` or
`~/.kube/config`), so `go run ./cmd/auto-agent` works against a kind cluster.
On SIGTERM it stops taking API requests, waits up to 15 seconds for running
handlers and leader loops (so a fix in flight is still audited), sends its
last events, and only then closes the event and audit logs. Slack gets one
"leading" notice per leader term and one stop notice from the leader.

```bash
kubectl -n auto-agent logs -l app=auto-agent -c agent --tail=200
kubectl -n auto-agent get lease auto-agent-leader -o yaml
kubectl -n auto-agent get configmap auto-agent-config -o yaml
```

---

## 10. Architecture

### 10.1 Components

Two roles of one binary (ADR-001, `docs/adr/ADR-001-node-and-controller-roles.md`):

```
   +--------------- node agent (DaemonSet, every node) ----------------+
   | pods on this node --> handlers (crashloop, OOM, image pull, ...)   |
   | this node ----------> node pressure (own node only)                |
   | events --> forwarder --(INTERNAL_TOKEN)--+                         |
   | :8080 serves /healthz, /readyz, /metrics only                      |
   +------------------------------------------|------------------------+
                                              v
   +--------------- controller (Deployment, 2 replicas) ---------------+
   | leader: cluster loops (jobs, rollouts, HPAs, PDBs, pod states,     |
   |         Prometheus checks, finalizers, ...) and the one event log  |
   | standby: proxies /api/ and /internal/ to the leader                |
   | :8080 dashboard + API (DASHBOARD_TOKEN), ingest, Slack callback    |
   +-------------------------------------------------------------------+

   every action, either role: applyMutation: mode -> guardrails -> rate limit
                              --> Kubernetes API (patch / delete / evict)
   alerts, tickets, PRs, LLM prompts --> internal/redact --> Slack, Jira, GitHub, LLM, Alertmanager
   dashboard + API --> watched namespaces only
```

| Package | Responsibility |
| --- | --- |
| `cmd/auto-agent` | Wiring per role (`AGENT_ROLE`), leader loops, leader proxy target |
| `internal/kube` | Detectors, handlers, the mutation gate, guardrails, dry-run log, audit log |
| `internal/policy` | Mode, watch and fix scope, thresholds; ConfigMap hot reload with immutable snapshots |
| `internal/crd` | AutoRemediationPolicy watcher and matching |
| `internal/leader` | Lease-based leader election; reports who leads |
| `internal/events` | Event log on the controller, forwarder on node agents |
| `internal/httpapi` | Dashboard, API, kubectl panel, Slack callback, auth |
| `internal/redact` | Masks secrets and personal data in everything sent out |
| `internal/obs` | Prometheus metrics, API error counting |
| `internal/slack`, `alertmanager`, `integrations`, `llm` | Outbound clients |
| `charts/auto-agent` | The deployment of record |

### 10.2 Design rules

These are in [CLAUDE.md](../CLAUDE.md) and enforced by tests:

1. One gate for workload and node remediation (`TestMutationsOnlyThroughGate`).
2. Safe by default: dry-run.
3. One actor per target: node actions only on the agent's own node; cluster
   loops only on the leader. Lease loss cancels the current scheduled pass.
4. The watch scope selects monitored workloads. The fix scope limits workload
   repairs. Node scheduling changes use a separate opt-in.
5. Policy is an immutable snapshot (`Deps.Policy()`).
6. Use merge patches and conflict retries. Review stale approvals separately.
7. RBAC matches the code exactly (`TestRBAC_ChartMatchesCode`).
8. Nothing leaves the cluster unredacted (`TestOutboundClientsRedact`).
9. Every inbound endpoint is authenticated.
10. Docs claim only what the code does.
11. Non-root, distroless, pinned images.

### 10.3 What happens when a pod crashloops (in `fix` mode)

1. The pod informer on that node sees the container waiting with reason
   `CrashLoopBackOff`.
2. The pod's namespace is checked against the watch scope and its annotations
   against `auto-agent.io/disable`; duplicates within the dedup window stop here.
3. Logs and events are collected and saved as a log bundle; the LLM is asked
   for a diagnosis if enabled.
4. `tryFixAction` hands "delete this pod" to the gate. The gate checks the
   fix scope, mode, policy readiness, then quiet hours, blast radius, CRD approval and the circuit breaker,
   then the rate limiter.
5. The pod is deleted; its controller recreates it. The action is written to
   the audit log, counted in `auto_agent_actions_total`, and recorded for
   recovery verification.
6. A redacted message goes to Slack and Alertmanager; a ticket is opened if
   configured.

In `dry-run`, step 5 is replaced by an entry in the dry-run log.

---

## 11. Security model

| Concern | How it is handled |
| --- | --- |
| Who can see the dashboard | Bearer token on every `/api/` route, constant-time compare; NetworkPolicy on port 8080 |
| What the agent can change | Writes only via namespaced Roles in the `fixCeiling` namespaces (one ClusterRole with `rbac.fixAnywhere`), plus node patch; no secrets by default |
| Leader lock abuse | Lease `get`/`update` pinned to `auto-agent-leader` |
| Forged Slack actions | Slack v0 signature with a 5 minute replay window |
| Data leaving the cluster | Redaction of keys, tokens, URL credentials, JWTs, emails and IPs in LLM, Slack, tickets, PR text and alerts; LLM off by default |
| The container | Distroless, uid 65532, read-only root, no capabilities, seccomp RuntimeDefault, digest-pinned images |
| Supply chain | govulncheck in `make verify`; CI scans the image with Trivy, attaches an SBOM and signs it with cosign |

More: [docs/wiki/15-security-hardening.md](wiki/15-security-hardening.md).

---

## 12. Developing

### 12.1 Commands

| Command | What it does |
| --- | --- |
| `make tools` | Installs pinned golangci-lint and govulncheck into `bin/tools` |
| `make build` | Builds `bin/auto-agent` with the version from `git describe` |
| `make test` | All tests with the race detector |
| `make lint` | go vet and golangci-lint on changed code |
| `make vuln` | govulncheck |
| `make check-writing` | Fails on em or en dashes anywhere (project writing rule) |
| `make helm-lint` | Lints the chart |
| `make coverage-check` | Fails if total coverage drops below `.coverage-floor` or the gate, redaction, rate limiting or API auth code is below 100 percent. The test helper `internal/httpx/httpxtest` is left out of the total by name, since it ships no code. It also fails any package below 90 percent |
| `make verify` | All of the above; the definition of done |
| `make e2e` | Full kind test (section 3, option C) |
| `make manifests` | Regenerates `deployment/02-rbac.yaml` from the chart |
| `make docker` | Builds the image with the version baked in |

### 12.2 Project rules

Read [CLAUDE.md](../CLAUDE.md) before changing code: the definition of done,
the architectural constraints, and where each kind of change is recorded.
Work is planned in [docs/plans/](plans/), tracked in
[tasks/ISSUES.md](../tasks/ISSUES.md) and [tasks/STATUS.md](../tasks/STATUS.md).

### 12.3 Adding a detector

1. Write a test first, in `internal/kube`, that seeds a fake cluster and
   asserts what the detector reports.
2. Implement it. If it reads a new kind of resource, add it to
   `typedAccessors` in `rbac_test.go` and grant it in
   `charts/auto-agent/templates/clusterrole.yaml`; the RBAC test fails until
   both agree.
3. Handle API errors with `countAPIError(err, "<resource>", ns)`; never
   discard them (`TestAPIErrorsAreNotSwallowed`). New settings go in
   `config.Load` (`internal/config`) and `docs/CONFIGURATION.md`; nothing
   else may call `os.Getenv`. Time comes from the component's `clock()`, so
   tests can drive it.
4. If it fixes something, hand the write to `tryFixAction` or
   `applyMutation`, and add it to `mutatingDrivers` in `gate_test.go` so it is
   tested in every mode and blocked state.
5. Call it from the right leader loop in `cmd/auto-agent/run.go`.
6. `make verify`, then `make e2e`.

### 12.4 Known gaps

See [tasks/ISSUES.md](../tasks/ISSUES.md). No issue is open as of 2026-10-12.
The [plans index](plans/README.md) lists delivered work and deferred proposals.
