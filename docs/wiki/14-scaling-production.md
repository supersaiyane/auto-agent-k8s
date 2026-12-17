# Scaling for Production

## Running at 100+ Nodes

### Pod Informer Scope
Each DaemonSet pod watches **only its own node's pods** via `NODE_NAME` field selector. At 100 nodes, this means:
- Each pod tracks ~50 pods (not 5000)
- No redundant API server connections
- Memory scales O(pods_per_node), not O(total_pods)

### Leader-Only Operations
Cluster-wide scanning (scaling, jobs, endpoints, quotas, PVCs, certs) runs only on the **leader pod**. One API server connection for all periodic scans.

### API Server Load

| Operation | Frequency | API calls |
|-----------|-----------|-----------|
| Pod informer (per node) | Event-driven | 1 watch connection per node |
| Node informer | Event-driven | 1 watch connection (shared) |
| Scaling loop | 30s | ~N deployments × 2 (list + update) |
| Workload scan | 2min | ~10 list calls across namespaces |
| Security scan | 5min | ~5 list calls |

**Tuning**: Increase scan intervals via periodic loop ticker values in `main.go`. For 500+ node clusters, consider 5min for workload scans.

### Rate Limiter Tuning

| Cluster Size | Recommended `MAX_ACTIONS_PER_10M` |
|---|---|
| Small (<20 nodes) | 10 (default) |
| Medium (20-100 nodes) | 30 |
| Large (100+ nodes) | 50-100 |

### Circuit Breaker Tuning

Default: 5 actions per workload per hour. For clusters with frequent deployments, increase to 10-15.

### Memory Usage

| Component | Per-pod memory |
|-----------|---------------|
| Pod informer cache | ~1MB per 100 pods on node |
| Event recorder | ~2MB (500 events) |
| CRD policy cache | ~100KB |
| Base agent | ~30MB |
| **Total** | **~35-50MB per pod** |

## High Availability

The DaemonSet ensures one agent pod per node. If a node goes down:
- That node's pod watcher stops (expected)
- Leader election transfers to another pod in ~15s
- Leader detects NotReady node from remaining pods
- Self-healing: no manual intervention needed

## Multi-Cluster (future)

Currently single-cluster. For multi-cluster:
- Deploy auto-agent DaemonSet in each cluster
- Point all dashboards to a shared Prometheus/Grafana
- Use separate namespaces/config per cluster

## Local mixed workload

Use option 52 on an idle host with Docker, kind, Helm, kubectl, Make,
Go, Bash and Python 3.9 or newer. Run from the repository root. The
runner builds the current checkout and uses a private kind cluster with
an empty repair scope in dry-run mode. No staging credentials are needed.

```bash
set -o pipefail
./run.sh 52 2>&1 | tee /tmp/auto-agent-workload.log
```

The modelled profile uses a three-replica Deployment, a two-replica
StatefulSet, a Job and three crashing pods. Each probe fails twice
before recovering on the same pod. The runner checks the UID and spec against the creation response with
the expected node binding,
looks for matching watcher logs and checks that the Job and rollout finish.
During a three-minute sampling window two clients race to update a
disposable policy annotation. Conflicts must retry without losing writes.
A separate budget race checks for one reservation and refused replay.

The local limits accepted on 2026-12-17 are a p95 queue delay upper bound of one
second, zero missed probes, zero watcher overflows or rescan retries,
zero HTTP 429 responses and no unresolved policy conflicts. Sampled
working sets must stay below 512 MiB per controller and 384 MiB per
watcher. The p95 is the first histogram bucket covering at least 95%
of new observations since the baseline. A missing sample fails the test.

Look for `PASS TEST-12 local workload and cluster cleanup`. Save the
redacted output. A pass covers this local profile only. Confirm workload
density, duration, integrations and thresholds with the staging operator
before using the results for a rollout decision.

## Representative soak test

Use an isolated dry-run cluster with an empty repair scope. Agree on workload
density, integration traffic, duration and limits before starting. Record the
image digest, node sizes and pod distribution so the run can be repeated.

1. Measure idle memory and request rates. Start the workload and record
   the time and identity of each injected, recoverable fault.
2. Have two clients update a disposable policy with version checks while
   faults arrive. Record conflicts, successful retries and the final version.
3. Sample memory, API throttling and queue delay during load and recovery.
   Compare injected faults with findings by workload UID and timestamp.
   Inspect ledger conflicts and verify counters against accepted actions.
4. Report peak memory, p95 queue delay, throttled requests, unresolved
   conflicts and missed findings against the agreed limits. Record missing
   measurements as unknown. Keep the pilot on hold if evidence is incomplete.
