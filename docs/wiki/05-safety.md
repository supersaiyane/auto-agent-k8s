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

The [hourly policy budget](../adr/ADR-004-policy-budgets.md) is shared by
controller and node agents. A failed attempt retains its reservation for
the rolling hour. Previewing a decision spends nothing. Process restarts
still clear local rate, blast radius and breaker counters.
See [configuration defaults](../CONFIGURATION.md).

## Reviewing a queued fix

`safety.requireApproval` blocks automatic action for a matching workload.
Only supported proposals enter the separate [approval queue](../adr/ADR-003-durable-approval-queue.md).
The queue persists through leader changes. The decision is stored before
execution, so an interruption can leave an approved item without a result.
Check the audit trail and live object before taking further action.

For example, a proposal to raise an HPA maximum from 10 to 15 becomes
obsolete if an operator sets it to 25. Reject the old proposal. Recheck
object identity, current values, workload labels and policy before approving.
[ISS-115](../../tasks/ISSUES.md) adds the following checks after the
approver decision is stored. A blocked decision cannot be replayed.

| Approved change | What the controller checks again |
| --- | --- |
| Raise HPA maximum | Autoscaler and target identities, current cap, sustained scaling pressure and current ceilings |
| Resume Deployment | Same deployment generation, still paused |
| Expand claim | Same claim version, requested growth and current StorageClass expansion permission |
| Delete stuck DaemonSet pods | Original owner and pod identities, readiness duration and ownership for every selected pod before deletion |
| Start a Job | Original CronJob identity and version, suspension and a final read before creation |
| Raise CPU limit | Original pod and owner, ReplicaSet chain where applicable, current template container and prior CPU limit |

For policy matching the controller reads current pod template labels or
claim labels. Patches carry the current resource version. Each pod delete
has UID and version preconditions. Older records without identity fail
closed. Reject pending items from older builds and wait for fresh proposals.
Use a coordinated controller upgrade so an older leader cannot bypass
these checks. The controller now needs ReplicaSet get access.

Kubernetes does not apply a multi-object transaction here. A related object
can change after validation, and a batch deletion can partially complete.
Inspect the live workload after a conflict. Review the
[implementation](../../internal/kube/approval_identity.go) and
[regressions](../../internal/kube/approval_identity_test.go).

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
