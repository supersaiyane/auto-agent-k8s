# Remediation safety

Start with [dry-run and one test namespace](../GUIDE.md#42-install-in-dry-run-always-start-here).
The agent still maintains its lease, stores settings and can send notifications.
A simulation does not reserve capacity or predict the total number of actions
across nodes.

## How a repair is decided

| Check | What to look for |
| --- | --- |
| Scope | The effective workload fix list is the saved dashboard selection or the Helm list, constrained by the fix ceiling. Node cordoning has a separate switch. |
| Mode | `observe` monitors, `suggest` describes repairs, `dry-run` simulates eligible repairs and `fix` permits execution. |
| Readiness | The gate rejects cancelled operations and waits for the initial policy list. On lease loss, scheduled leader checks receive cancellation. |
| Guardrails | Quiet hours suppress actions. Blast radius limits distinct namespaces. A circuit breaker limits repeated attempts for a workload. |
| Workload policy | When labels are available, matching policies requiring manual approval take precedence, followed by name in ascending order. The first match applies. |
| Capacity | A missing or exhausted limiter blocks the action. Cleanup uses its own limiter and skips the blast radius and circuit breaker. |
| Execution | The agent records the gate outcome. For repairs with recovery tracking, check `/api/fixes` to see whether the workload recovered. |

Deduplication happens in individual handlers. HPA coexistence applies to
scaling. See [the gate](../../internal/kube/gate.go) and
[guardrails](../../internal/kube/guardrails.go) for the exact checks.

## What the limits cover

Each agent process maintains its own in-memory counters. A policy shared by
pods on different nodes can exceed its configured hourly target across those
nodes. Within a process, concurrent handlers can both pass a check before
either records success. Restarting clears the counters. See
[ISS-113](../../tasks/ISSUES.md) and [configuration defaults](../CONFIGURATION.md).

## Reviewing a queued fix

`safety.requireApproval` blocks automatic action for a matching workload.
Only supported proposals enter the separate [approval queue](../adr/ADR-003-durable-approval-queue.md).
The queue persists through leader changes. The decision is stored before
execution, so an interruption can leave an approved item without a result.
Check the audit trail and live object before taking further action.

For example, a proposal to raise an HPA maximum from 10 to 15 becomes
obsolete if an operator sets it to 25. Reject the old proposal. Recheck
object identity, current values, workload labels and policy before approving.
Automatic revalidation remains incomplete ([ISS-115](../../tasks/ISSUES.md)).

## Node safety

Pressure detection stays active with `agent.nodeRemediation=false`.
Enabling the switch adds node patch permissions and allows the chart to
grant pod eviction in the configured write scope. In fix mode, the local
agent can cordon its node even with an empty workload fix scope.

A failed or blocked cordon stops eviction. For an already cordoned node,
the agent can request eviction of eligible pods inside the fix scope.
It skips critical and StatefulSet pods and uses the Eviction API, which
can refuse a request under a PodDisruptionBudget. On recovery, the agent
only attempts to uncordon nodes marked `auto-agent.io/cordoned=true`.

[Inspect marked nodes](../GUIDE.md#45-upgrade-and-uninstall) before
disabling node actions or uninstalling. To pause repairs, follow the
[mode change procedure](../GUIDE.md#44-turn-on-fixing).
