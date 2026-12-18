# Engineering plans

The [v1.2.0 staging checklist](../releases/v1.2.0.md) covers the current
release. Use the [feature inventory](../wiki/23-feature-status.md) for test
references and the [findings tracker](../../tasks/ISSUES.md) for defects.

## Safety test expansion

[PLAN-008](PLAN-008-e2e-safety.md) adds separate dry-run, refusal and
permitted repair tests. Local checks cover leadership changes, policy conflicts, API recovery and workload reloads. The [backlog](../../README.md#upcoming-features) is on hold, including the scheduling decision.

## Delivered work

| Plan | Delivered scope | Boundary |
| --- | --- | --- |
| [PLAN-001](PLAN-001-safety-hardening.md) | Remediation gate, workload scope, token authentication and test infrastructure | Dashboard authentication uses a shared bearer token. |
| [PLAN-002](PLAN-002-reload-coverage-and-gaps.md) | Split roles, reloads, policy controls, detector coverage and escalation | Quota exhaustion stays guided under ISS-077. |
| [PLAN-003](PLAN-003-terminal.md) | Scoped read-only terminal with redacted output | Write commands are outside its scope. |
| [PLAN-004](PLAN-004-durable-approvals-and-coverage.md) | Durable approvals, guard tests, coverage and mutation checks | Deployment history is available. The unused incident correlation function was removed under ISS-095. |

## Deferred work

These are planning notes. No implementation or delivery date is scheduled.
Revisit each proposal with an owner before development.

| Proposal | Decision needed before implementation |
| --- | --- |
| [PLAN-009](PLAN-009-asrf.md) · [Development plan](PLAN-009-development.md) | How can policy enforcement remain independent of the task worker while preserving existing permissions and behavior by default? |
| [PLAN-005](PLAN-005-incident-grouping.md) | Which signals justify grouping and which must remain independent? |
| [PLAN-006](PLAN-006-dashboard-oidc.md) | Which issuer, claims and groups grant each dashboard permission? |
| [PLAN-007](PLAN-007-quota-ceilings.md) | Which namespaces, resources, budgets and named approvers may authorize increases? |
