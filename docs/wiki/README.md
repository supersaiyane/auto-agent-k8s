# Auto-Agent Wiki

**New here?** [Start with an example and choose a path](01-overview.md). For the full guide see [docs/GUIDE.md](../GUIDE.md) (concepts, local try-out, deploy, dashboard, API, operations, troubleshooting, architecture, development).

For an existing installation, start with the [upgrade checklist](../GUIDE.md#45-upgrade-and-uninstall), [safety guide](05-safety.md) and [project status](../../tasks/STATUS.md).

[Find a feature by symptom](23-feature-status.md#find-a-feature-by-symptom) or search the [detector list](04-detection.md).

## Getting Started
1. [Overview](01-overview.md): What it is, architecture, feature summary
2. [Choose an installation](02-quickstart.md) and [practice a failure](08-testing.md#practice-a-failure-safely).

## Configuration
[Enable a feature on an installed cluster](24-enable-features.md) with verification and rollback.
3. [Configuration Reference](03-configuration.md): All settings, modes, env vars
4. [CRD Reference](17-crd-reference.md): AutoRemediationPolicy per-workload policies

## Detection & Safety
5. [Issue Detectors](04-detection.md): Every issue by category with severity, timing, action
6. [Safety & Guardrails](05-safety.md): fix scope, mode, guardrails and rate limit
7. [Operator Runbooks](12-runbooks.md): Manual steps for each issue type

## Dashboard & APIs
8. [Dashboard Guide](06-dashboard.md): points to GUIDE section 6
9. [API Reference](16-api-reference.md): Routes and examples
10. [Metrics & Alerting](18-metrics-alerting.md): Prometheus metrics, Grafana, alert rules

## Integrations
11. [Integrations](07-integrations.md): Slack, LLM, GitOps, Jira, PagerDuty, Kubecost

## Operations
12. [Deployment Guide](09-deployment.md): Raw manifests and deployment script
13. [Cost Optimization](13-cost-optimization.md): Pricing sources, waste identification
14. [Scaling for Production](14-scaling-production.md): 100+ nodes, tuning, HA
15. [Security Hardening](15-security-hardening.md): RBAC, secrets, network policies

## Development
16. [Architecture Deep Dive](10-architecture.md): Package structure, event flow, data persistence
17. [Testing Guide](08-testing.md): Chaos suite, unit tests, break-fix manual testing
18. [Contributing](20-contributing.md): Add a new detector, PR checklist
19. [Historical changelog through v1.0.0](19-changelog.md) and [subsequent changes](../../tasks/STATUS.md)

## Reference
20. [Troubleshooting](11-troubleshooting.md): Every error mapped to root cause + fix
21. [FAQ](21-faq.md): 30+ real questions answered
22. [Comparison](22-comparison.md): Auto-Agent vs Kubecost vs PagerDuty vs Datadog
23. [Feature Status](23-feature-status.md): What's actually running vs what needs configuration
