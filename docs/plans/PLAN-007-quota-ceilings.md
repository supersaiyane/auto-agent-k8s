# PLAN-007 | Bounded ResourceQuota increases

**Deferred.** The final decision in [PLAN-002](PLAN-002-reload-coverage-and-gaps.md)
keeps quota findings at guided remediation. [ISS-077](../../tasks/ISSUES.md#closed-by-decision)
remains closed by decision until an owner supplies a ceiling policy.

## Proposed behavior

Keep automatic changes disabled by default. Require a namespace, resource,
maximum quantity, maximum increment and named approver. Show current usage,
the proposed delta and the resulting hard limit. Recheck identity, policy,
approval and available capacity through the existing gate before any write.

## Acceptance before rollout

- Missing limits, ambiguous units, stale approvals, conflicting updates or
  insufficient permissions leave the quota unchanged.
- Test exact limits and excessive increments with CPU, memory and object
  counts. A replay must never grant a second increase.
- Verify dry-run makes no quota writes. In a disposable namespace verify
  the approved patch, audit trail and a recovery procedure that accounts
  for resources allocated after the increase.

Agree on the capacity owner, permitted resources and cost limits before coding.
