# PLAN-005 | Group related incidents

**Deferred.** Deployment history and deduplication exist. [PLAN-004](PLAN-004-durable-approvals-and-coverage.md)
records the removal of an unused correlation function. This proposal concerns
multiple findings that share a cause.

## Proposed behavior

Group a node pressure signal and affected pod findings only with matching
resource identities, node placement and overlapping evidence. Retain each
finding, show the reason for the group and allow independent escalation
when confidence is low. Grouping alone grants no repair permission.

## Acceptance before rollout

- Replay a node pressure event and related pod failures. Verify a single
  notification with links to the underlying findings.
- Replay unrelated failures, rescheduled pods and reused names. Verify
  independent incidents remain visible across scope boundaries.
- Exercise leader changes, late evidence and recovery. Verify no duplicate
  action and no suppression of an unrelated critical alert.

Decide the grouping window, evidence rules and split behavior before coding.
