# Auto-agent for Kubernetes

The agent detects problems with pods, deployments, nodes, storage and
networking. It records evidence and can notify an operator. The default
mode is `dry-run`, so you can see proposed repairs before enabling them.

## Your first incident

This guide covers v1.2.0. Imagine your checkout service keeps crashing
after a release. A **pod** is the running copy of your application.
A **Deployment** describes which version should run and how many copies
Kubernetes should keep available. A **namespace** groups resources, so
similarly named applications in different teams can be distinguished.

1. Open **Events** and select the affected namespace. Find the workload
   and read the reason. `CrashLoopBackOff` means Kubernetes is waiting
   before retrying a container that keeps exiting.
2. Check **Deploys** for a recent change and inspect the application logs.
   If the release points to a missing database, restarting the same code
   will not restore the database. Ask the service owner to correct the
   connection or restore the dependency.
3. Read **Dry run** for proposed changes and **Audit** for policy decisions.
   A simulated restart leaves the workload alone. Check readiness and
   application health before declaring recovery.

Use the agent to surface repeating failures and review possible repairs.
Keep repairs off during an investigation, when another tool owns the same
change, or when you cannot predict the impact of a restart. A namespace
filter changes the display only. Cordon affects scheduling across the node.

## What happens during an incident

| Signal | What the agent can do |
| --- | --- |
| Pod keeps crashing | Record logs and events, suggest a restart and track recovery for supported workloads |
| Container runs out of memory | With GitOps configured, propose a memory change for review |
| Deployment stops progressing | Propose or perform a rollback when the gate permits it |
| Node reports disk or memory pressure | Report pressure. Node cordoning and pod eviction require separate opt-in |

## Where the work runs

A **node** is a machine in the cluster. A **DaemonSet** runs a watcher on
each eligible node. A controller Deployment serves
the dashboard and API. One elected controller runs scheduled cluster
checks. On lease loss, scheduled checks receive cancellation.

[Architecture](10-architecture.md) explains the roles.
[Safety](05-safety.md) explains scope, policy selection and approvals.
[Feature status](23-feature-status.md) lists optional integrations.

## Start here

- **Try it** with a temporary cluster on your laptop. [Try a local kind cluster](../GUIDE.md#3-try-it-locally-in-10-minutes).
- **Install it** using the [deployment choices](02-quickstart.md) and the [signed package checklist](../releases/v1.2.0.md).
- **Operate it** with the [dashboard](06-dashboard.md) and [incident runbooks](12-runbooks.md).
- [Check chart and image compatibility](../GUIDE.md#45-upgrade-and-uninstall) before upgrading.
- [Review open work](../../tasks/STATUS.md#remaining-work) before enabling unattended repairs.

The [Go module](../../go.mod), [Dockerfile](../../Dockerfile) and
[Helm chart](../../charts/auto-agent/) define the build and deployment versions.
