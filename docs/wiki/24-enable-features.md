# Enable a feature on an installed cluster

Use this guide for the v1.2.0 Helm chart on an isolated pilot. First
[choose a feature by symptom](23-feature-status.md#find-a-feature-by-symptom).
Follow the row to the reference for each setting's exact value, default,
valid range, effect and source. Start with a single change. Keep the
previous reviewed private values and verified chart available.

## Before making a change

Confirm the intended context, release and namespace. Set the shell variables
in the same Bash session. Replace the example context with the staging
context you already verified. Work in the private directory holding the
[verified package](../releases/v1.2.0.md#distribution). These commands assume
an existing release named auto-agent, a pilot namespace and a complete
private base values file. Never publish that file or rendered Secrets.

```bash
set -eu
ctx=reviewed-staging-context
chart=./auto-agent-1.2.0.tgz
base=./stage-values.yaml
test -r "$chart" && test -r "$base"
kubectl --context "$ctx" get ns pilot
helm history auto-agent --kube-context "$ctx" -n auto-agent
```

Confirm the existing release uses dry-run, node remediation is off and
no stale image overrides are in the base. Check **Settings** for a saved
scope choice. A saved choice survives upgrades. Record the known good Helm
revision. Stop if the target or current permissions are unexpected.

## Worked example: preview configuration reloads

Save this as `feature.yaml` in the private directory. This grants repair
permissions in the pilot namespace while keeping repair execution in
dry-run. Use only on a dedicated lab approved for these roles. For a
read-only stage keep both repair lists empty and expect suggestions.

```yaml
agent:
  watchNamespaces: [pilot]
  fixNamespaces: [pilot]
  fixCeiling: [pilot]
  mode: dry-run
  nodeRemediation: false
reload:
  enabled: true
  secrets: false
  reloadOn: auto
  debounce: 10s
```

### Apply and check

Use the following process with any reviewed overlay in this guide. Review
the [restart rules](../CONFIGURATION.md#how-configuration-reaches-the-agent).
Restarting both roles below refreshes startup-only values and briefly
interrupts monitoring. Plan an appropriate maintenance window.

```bash
helm lint "$chart" -f "$base" -f feature.yaml
helm upgrade auto-agent "$chart" --kube-context "$ctx" -n auto-agent \
  -f "$base" -f feature.yaml --set agent.mode=dry-run \
  --set agent.nodeRemediation=false --wait --timeout 5m
kubectl --context "$ctx" -n auto-agent rollout restart deployment/auto-agent-controller daemonset/auto-agent
for target in deployment/auto-agent-controller daemonset/auto-agent; do
  kubectl --context "$ctx" -n auto-agent rollout status "$target" --timeout=180s
done
kubectl --context "$ctx" -n auto-agent get configmap auto-agent-config -o jsonpath='{.data.AUTO_MODE}{"\n"}'
```

Expect both rollouts to finish and the mode to read `dry-run`. Compare
the running image IDs with your signed digest. Confirm the scope in
**Settings**. Run this exercise with unused resource names in the lab.

```bash
pilot() { kubectl --context "$ctx" -n pilot "$@"; }
pilot create configmap reload-example --from-literal=level=info
pilot create deployment reload-example --image=busybox:1.36 -- sh -c 'sleep 3600'
pilot set env deployment/reload-example --from=configmap/reload-example --keys=level
pilot rollout status deployment/reload-example --timeout=120s
pod_id() { pilot get pods -l app=reload-example -o jsonpath='{.items[*].metadata.uid}'; }
before=$(pod_id)
test -n "$before"
pilot patch configmap reload-example --type merge -p '{"data":{"level":"debug"}}'
```

Wait beyond the debounce interval. In **Reloads**, look for the
`configmap/reload-example` record, key `level` and a simulated restart.
A plain file mount may update in place. This example uses an environment
variable so that the changed key needs a restart. If the result is missing,
check watch scope, the controller leader, read permissions and the workload
reference. Check the old pod stayed in place, then remove only this fixture.

```bash
test "$before" = "$(pod_id)"
pilot delete deployment reload-example
pilot delete configmap reload-example
```

### Undo

Remove the overlay from your deploy configuration. Restore the recorded
[reviewed dry-run revision](02-quickstart.md#upgrade-roll-back-or-remove).
Repeat the restart and verification steps for startup-only settings.
Remove a saved dashboard override separately if it was changed. Verify no
additional actions or external deliveries occur. Rollback cannot recall
messages, cancel a committed change, shrink storage or undo earlier writes.
Review generated credentials, external access and any lingering resources.

## Feature recipes

In each table a dotted key denotes the YAML nesting in `feature.yaml`.
For example, `reload.secrets` belongs under `reload`. Use the common
apply, check and undo procedure above. The [configuration reference](../CONFIGURATION.md)
maps these options to ConfigMap and Secret keys for raw installations.
Raw users should change their source values and render matching RBAC
and workloads together. Follow the [manual installation path](02-quickstart.md#manual-yaml)
on a separate lab to test the result. Keep generated YAML free of secrets.

### Monitoring and remediation

| Feature | How to enable or adjust | Verify and disable |
| --- | --- | --- |
| Automatic detectors, event history, leader election and deduplication | Installed with the chart. Set `agent.watchNamespaces: [pilot]` and choose [loop intervals](../CONFIGURATION.md#loop-timing). | Check Events, Audit and controller Lease. Restrict watch scope to a reviewed list. An empty watch list widens coverage. |
| Dashboard, read-only terminal and API | Set a private `dashboard.token`, restrict `networkPolicy.allowFromNamespaces` and [forward the port](../GUIDE.md#61-open-it). | Sign in, run a listed read command, sign out and stop forwarding. Rotate the token to revoke old access. Empty token disables the API. |
| Workload restart, rollback, cleanup and scaling | Preview in Dry run. Use [fix mode](../GUIDE.md#44-turn-on-fixing) only after an explicit pilot decision. Limit the scope and [guardrails](../CONFIGURATION.md#guardrails). | Inspect Audit, Fixes and target health. Return to dry-run and revoke scope. A suggested action may still need an operator. |
| Per-workload policy and hourly limits | Use the [policy example](../GUIDE.md#85-per-workload-policies-crd) with a matching test label and namespace. Set `spec.safety.maxActionsPerHour` for the selected workload. | Inspect the matching decision and remaining budget. Restore the prior policy before widening scope. Never clear the ledger to retry. |
| Node cordon and eviction | Keep off in staging. See [node safety](05-safety.md#node-safety) before any separately approved change to `agent.nodeRemediation`. | Check scheduling, pressure and disruption budgets. Review agent-marked nodes before disabling. Disabling leaves existing cordons in place. |
| Secret reload and Argo Rollouts | Use [Secret reload](../GUIDE.md#88-reloading-on-secret-changes) only with approved Secret read access. Install the Rollout CRD before starting the controller. | Test a synthetic key in Reloads. Restore `reload.secrets: false` and check read grants. Set `reload.enabled: false` to stop workload reloads. |
| Metrics, HPA and scaling gates | Set `metricsProvider.type: prometheus` and `metricsProvider.prometheusUrl` or use `metrics-server` for CPU. Leave `agent.hpaCoexistence` on. See [scaling](../CONFIGURATION.md#scaling). | Check the source query and proposed change. Remove custom queries to restore CPU-only gating. Disabling a gate can increase activity. |
| Learned baselines and custom anomalies | Enable `learning.enabled` for CPU baselines. Configure Prometheus and [policy rules](17-crd-reference.md) for custom queries. | Check Baselines after sampling. Remove the test rule and disable learning separately. |
| Network and certificate checks | Configure [approved probe targets](../GUIDE.md#89-network-checks). TLS expiry checks need `rbac.readTLSSecrets` within the ceiling. | Compare per-node observations. Remove optional targets and turn off the TLS grant. Verify other Secret consumers separately. |
| Admission and mirror | Review [certificate requirements](../CONFIGURATION.md#admission-webhook). Enable `webhook.enabled` with cert-manager or a trusted certificate. For rewriting, explicitly set `images.mirror.enabled`, `prefix` and `allowList` under that mirror. | Test only on an isolated cluster. Admission can change new pods even in dry-run. Check actual images. Disable mirror and webhook and inspect registrations before removing certificates. |
| Guided actions | Quota, LimitRange and other guided findings appear when their detection inputs exist. | Use [runbooks](12-runbooks.md) to investigate. There is no automatic quota increase setting. |

### External integrations

Use sandbox destinations only. Dry-run governs workload repairs. It can
still send alerts and data outside the cluster. Authorize destinations
and inspect redacted payloads first. Install a test credential through
your Secret manager in the agent namespace. For keys without a dedicated
Helm value, use this pattern with an existing Secret. Merge it into your
complete `env` list because an overlay replaces a list.

```yaml
env:
  - name: LLM_API_KEY
    valueFrom:
      secretKeyRef:
        name: pilot-integrations
        key: llm-key
```

| Destination | Configuration and prerequisites | Test and remove |
| --- | --- | --- |
| Slack and approvals | Private `slack.webhookUrl`, optional `slack.channelWebhooks`. [Interactive approvals](07-integrations.md#slack) need `slack.signingSecret`, a reachable signed callback and `approvals.groups` with authorized Slack IDs. | Confirm a test notification. Verify rejection and expiry before enabling repairs. Clear groups, remove callback and revoke webhooks. |
| Alertmanager, PagerDuty, OpsGenie, email | [Notifications](../CONFIGURATION.md#notifications-and-diagnosis) and [escalation](../CONFIGURATION.md#escalation) specify `alertmanager.url`, private routing and API keys or SMTP settings and recipients. | Confirm a synthetic event at a test receiver. Remove endpoints and revoke credentials. Never test against an on-call rotation. |
| GitHub or GitLab changes | Set `gitops.provider`, `gitops.repo`, `gitops.branch`, `gitops.valuesFile` and supply `GIT_TOKEN` as above. Keep `gitops.mode: pr`. | Test in a disposable repository. Review the proposed memory change after an eligible OOM event. Close the request and revoke access. Live mode writes directly. |
| GitHub Issues or Jira | Set `tickets.enabled: true`, choose `tickets.provider` and [repository or project](../CONFIGURATION.md#tickets-and-gitops). Supply `GITHUB_TOKEN` or `JIRA_EMAIL` and `JIRA_TOKEN`. | Check the test ticket and duplicate handling. Disable tickets, close fixtures and revoke credentials. |
| LLM diagnosis | Use the Secret example and set `llm.enabled: true`, `llm.apiUrl` and `llm.model` for an approved endpoint. | Inspect synthetic diagnosis output and gateway logs. Set enabled false, remove the reference and revoke access. |
| Logs and audit | Select `logs.store` as `efs`, `s3` or `none`. [Storage settings](../CONFIGURATION.md#logs-audit-and-retention) need a mounted path or bucket access. | Verify a synthetic bundle and retention. Set store to none to stop bundles. Audit records and existing objects need separate retention controls. |
| Costs and sizing | Select manual prices, `cost.kubecostUrl` or `cost.opencostUrl` per [Cost tab](../CONFIGURATION.md#cost-tab). | Check source, units and currency in Cost. Clear overrides to restore estimates. Remove optional cost tools separately. |
| Metrics export and tracing | [Scrape metrics](18-metrics-alerting.md) from an allowed namespace. Set `tracing.enabled: true` and `tracing.endpoint` to a test OTLP HTTP collector. | Confirm counters and a test finding span. Disable tracing and remove the scrape job independently. |

For each integration remove the Secret reference before deleting the
credential. Repeat the startup rollout and check that pods remain ready.
