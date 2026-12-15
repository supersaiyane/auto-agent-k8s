# Auto-agent for Kubernetes

The agent detects problems with pods, deployments, nodes, storage and
networking. It records evidence and can notify an operator. The default
mode is `dry-run`, so you can see proposed repairs before enabling them.

## What happens during an incident

| Signal | What the agent can do |
| --- | --- |
| Pod keeps crashing | Record logs and events, suggest a restart and track recovery for supported workloads |
| Container runs out of memory | With GitOps configured, propose a memory change for review |
| Deployment stops progressing | Propose or perform a rollback when the gate permits it |
| Node reports disk or memory pressure | Report pressure. Node cordoning and pod eviction require separate opt-in |

## Where the work runs

A DaemonSet watches local pods and nodes. A controller Deployment serves
the dashboard and API. One elected controller runs scheduled cluster
checks. On lease loss, scheduled checks receive cancellation.

[Architecture](10-architecture.md) explains the roles.
[Safety](05-safety.md) explains scope, policy selection and approvals.
[Feature status](23-feature-status.md) lists optional integrations.

## Start here

- [Try a local kind cluster](../GUIDE.md#3-try-it-locally-in-10-minutes).
- [Check chart and image compatibility](../GUIDE.md#45-upgrade-and-uninstall) before upgrading.
- [Review open work](../../tasks/STATUS.md#remaining-work) before enabling unattended repairs.

The [Go module](../../go.mod), [Dockerfile](../../Dockerfile) and
[Helm chart](../../charts/auto-agent/) define the build and deployment versions.
