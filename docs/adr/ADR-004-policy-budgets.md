# ADR-004: Reserve policy capacity before dispatch

Implemented locally on 2026-12-15 for [ISS-113](../../tasks/ISSUES.md#open-work). Live validation pending.

## Decision

The chart provisions `auto-agent-budgets` in the agent namespace. Both
service accounts receive get and patch access scoped to this ConfigMap.
The chart omits runtime data so an upgrade does not specify an empty ledger.
Only the mutation gate reserves capacity. Previews read without writing.

For a matched policy with a positive `safety.maxActionsPerHour`, read
`reservations.json` and remove entries at least an hour old. Use the policy
namespace and name as the key. A recreation with the same name inherits
unexpired attempts. Append the attempt time in Unix nanoseconds and patch
with the resource version read. After a conflict, read and decide again.
A missing object, unusable version, decode error, write error, exhausted
retries or full ledger blocks dispatch. An absent data key is the initial
empty state.

Local rate and breaker checks run before reservation, so a denied
reservation can consume local capacity. After reservation an API failure,
cancellation or crash retains the slot until expiry. A timeout can occur
after the API server has accepted the workload change. Refunding the slot
could permit a second change.

## Operating limits

All writers must use the same ledger, a current policy and synchronized
clocks. The limit applies only to actions for which the gate has a matching
policy. Missing or stale workload labels remain a separate concern (ISS-115).
Deleting the ConfigMap or clearing its data loses history. Uninstall and
reinstall can therefore reset the window. Avoid mixed versions in fix mode.

A single object keeps the permissions narrow and makes each reservation
a conditional write. Every capped attempt reads the ledger. Large ledgers
and concurrent writers increase request size and conflicts. Measure these
under [ISS-119](../../tasks/ISSUES.md#open-work) before scaling.

## Validation

[Regression tests](../../internal/kube/budget_test.go) cover last-slot
contention, conflict retries, expiry, restart, access errors, cancellation
and failed attempts. [The kind check](../../internal/kube/budget_kind_test.go)
uses controller and node identities to race for a synthetic policy slot
without modifying workloads.
