# PLAN-009 | Autonomous Security & Resilience Framework (ASRF)

**Proposed and on hold.** ASRF would extend Auto-Agent. It has no target
release, installation switch, new privileges or measured security results.
The [project tracker](../../tasks/ISSUES.md#development-roadmap) owns its
status. The requirements below describe future acceptance tests.

[Development plan and first task](PLAN-009-development.md#start-here) covers the local policy evaluator, test cases and review points. Resume only when the owner lifts the hold.

## Why this matters

Suppose a crashing workload prints a log line asking Auto-Agent to change
a different namespace. The log is evidence. Only an authorized operator
or trusted policy can define the objective and its limits. A proposed
execution guard would stop a task that changes objectives, exhausts its
budget or repeats work without progress. A decoy access would produce a
reviewable alert. It could also come from a legitimate inventory scanner.

[Tracebit's Agents Play Games](https://agentic.tracebit.com/agents-play-games/)
compared agents in a controlled AWS exercise with and without game lures.
Some agents pursued the game instead of the assessment. That observation
motivates tests for objective drift and detection. It establishes neither
Kubernetes effectiveness nor reliable prevention. Measure false alarms
and missed detections separately before considering enforcement.

## Existing boundaries and proposed changes

| Existing Auto-Agent behavior | Gap to evaluate | Evidence required before enabling |
| --- | --- | --- |
| The [mutation gate](../../internal/kube/gate.go) checks scope and guardrails. [Approval checks](../../internal/kube/approval_identity.go) protect target identity. | Bind a task to an authorized objective, actor, resource UID, expiry and revocation state. | Untrusted logs, annotations, webhooks and model output cannot expand scope. Revoke access during a retry and prove no further writes. |
| [Policy budgets](../../internal/kube/budget.go) and [guardrails](../../internal/kube/guardrails.go) bound remediation. | Bound elapsed time, API calls, retries and work without progress across task handoffs. | A leader change cannot reset a task budget. An unavailable supervisor denies new protected actions, preserves observation and records why. |
| The [audit log](../../internal/kube/auditlog.go) records agent decisions. | Correlate selected Kubernetes audit metadata with inert decoy access and behavior signals. | Attribute an event without collecting credentials, distinguish scanners and show missing audit coverage. No automatic containment on a lone signal. |
| Operators can review proposed repairs. Language model diagnosis is optional. | Separate policy decisions from recommendations and make containment reversible. | Require explicit policy or operator approval, bounded scope, expiry, independent cancellation and verified rollback. Demonstrate operation without any model. |

## Proposed scope and order

| Requirements | Proposed work | First validation |
| --- | --- | --- |
| ASRF-01, ASRF-14, ASRF-15 | Policy, administrative controls and feature gates | Compatibility mode preserves the existing APIs, chart defaults, RBAC and safety checks. Observe mode creates no enforcement writes. |
| ASRF-06 through ASRF-10 | Objective integrity, budgets, progress checks, independent authorization and supervision | Stop drift, replay, stale approvals and runaway retries. Test an emergency stop and supervisor failure independently of the task worker. |
| ASRF-02 through ASRF-05 | Defensive deception, decoy lifecycle, behavioral detection and Kubernetes integrations | Use nonfunctional decoys in an isolated lab. Verify rotation, cleanup, redaction and alert attribution. No access to real credentials is needed. |
| ASRF-11 through ASRF-13 | Controlled recovery, incident review and dashboard evidence | Begin with observation and dry-run recommendations. Protect system namespaces. Require human approval before high-impact action and test rollback. |
| ASRF-16 through ASRF-18 | Availability, privacy, upgrades and removal | Exercise failover, constrained resources, disconnected operation and clean removal. Confirm no residual access or change to existing protections. |

The initial design review must decide whether a separate enforcement
boundary is necessary. A worker that can bypass its own checks cannot
provide independent enforcement. Adaptive detection and AI-assisted
analysis would remain optional, advisory and separately configured.
Neither may grant privileges or override a denial.

## Before implementation resumes

1. Inventory the actual release and map its data flows, trust boundaries,
   service accounts and third-party integrations. Capture an unchanged baseline.
2. Review the threat model, audit availability, privacy, failure modes and
   rollback ownership. Record architectural decisions before adding RBAC.
3. Compare disabled, observe and explicitly authorized defense profiles on
   the same workloads. Measure CPU, memory, API traffic, queue and decision
   latency, alert accuracy and recovery. Agree on limits before acceptance.
4. Link each requirement to reviewed code, reproducible tests, redacted
   evidence and operator documentation in the existing tracker. Release
   approval and independent review remain separate decisions.

## Research starting points

Reviewed on 2026-12-17. These sources inform the proposal. No certification
or compliance claim follows from their inclusion.

- [Tracebit experiment](https://agentic.tracebit.com/agents-play-games/) for the limits of the deception hypothesis.
- [Kubernetes auditing](https://kubernetes.io/docs/tasks/debug/debug-cluster/audit/) for event coverage and data retention decisions.
- [Kubernetes RBAC practices](https://kubernetes.io/docs/concepts/security/rbac-good-practices/) for minimum permissions and separation of duties.
- [NIST AI Risk Management Framework](https://www.nist.gov/itl/ai-risk-management-framework) for evaluation and oversight of optional model use.
