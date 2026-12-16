# PLAN-006 | Dashboard OIDC sign-in

**Deferred.** [PLAN-001](PLAN-001-safety-hardening.md) allowed token or
OIDC authentication. The deployed dashboard uses a shared token. Slack
approval identities are separate.

## Proposed behavior

Use an approved issuer for browser sign-in. Bind audit entries to stable
issuer and subject identifiers. Map trusted groups to read, scope change
and approval privileges. Preserve namespace ceilings and deny unmapped
permissions. Decide how existing automation will authenticate during migration.

## Acceptance before rollout

- Verify issuer, audience, expiry, login state, session termination and key rotation.
- Confirm viewers cannot change scope or approve actions. Exercise group
  removal, provider outage and denied access across namespaces.
- Confirm audit records distinguish people without logging tokens or claims
  containing sensitive information. Test rollback to the documented token mode.

Select the issuer, group map, session policy and migration path before coding.
