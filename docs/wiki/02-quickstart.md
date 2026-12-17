# Choose an installation

For v1.2.0, choose one path per cluster. **kind** runs Kubernetes inside
Docker on your laptop. **Helm** installs a versioned package called a
chart. **Raw YAML** describes the individual Kubernetes objects.

| Goal | Use | What to expect |
| --- | --- | --- |
| Run a disposable local check | From a source checkout run `./run.sh 4` (Helm) or `./run.sh 5` (raw). | A passing test removes its own cluster. No persistent dashboard. See [requirements and cleanup](../GUIDE.md#isolated-test-clusters). |
| Check all three local install paths | Run [option 50](08-testing.md#verify-the-installation-guide) from a checkout. | Three disposable clusters, one at a time. Use the private lab below for hands-on practice. |
| Explore the dashboard on your laptop | Create the private lab below, then use the deployment script. | A local image and a running agent you can inspect. |
| Review every object before applying | Create the private lab, then follow the manual YAML sequence. | Same generated objects, manual image loading and credential creation. |
| Pilot a signed release | Use the packaged Helm chart on isolated Linux AMD64 staging nodes. | A pinned image, upgrade history and an explicit rollback path. |

Run the examples in Bash from the repository root. Use a separate shell
for the lab. You need kubectl and permission to create namespaces,
cluster roles, bindings, a custom resource definition (CRD), Secrets and
workloads. An administrator should review cluster-wide access first.
Never mix a manually managed installation and a Helm release in the same
namespace. Stop on any error.

## Private lab

Install Docker, kind and kubectl. Check Docker is running. This creates a
new cluster and keeps its credentials separate from your usual context.

```bash
set -eu
docker info >/dev/null
lab=$(mktemp -d)
export KUBECONFIG="$lab/config"
name="agent-lab-$(date +%s)"
kind create cluster --name "$name" --kubeconfig "$KUBECONFIG" --wait 120s
ctx="kind-$name"
test "$(kubectl config current-context)" = "$ctx"
kubectl get nodes
```

Expect a Ready node. Choose **one** of these installation methods.

### Script

```bash
bash deployment/deploy.sh --context "$ctx" --no-port-forward
```

The script builds and loads the image, creates the demo namespaces and
waits for readiness. See [script options](09-deployment.md).

### Manual YAML

Inspect the files in [deployment](../../deployment) first. The write roles
need their namespaces before you apply the permissions.

```bash
docker build -t auto-agent:latest .
kind load docker-image auto-agent:latest --name "$name"
kubectl apply -f deployment/00-namespace.yaml -f deployment/01-crds.yaml
for ns in test1 test2 chaos; do kubectl create namespace "$ns"; done
kubectl apply -f deployment/02-rbac.yaml -f deployment/03-config.yaml
KUBECTL="kubectl --context $ctx" sh deployment/ensure-secret.sh auto-agent
kubectl apply -f deployment/04-agent.yaml
```

## Staging with Helm

Install Helm, GitHub CLI and cosign. Use an approved staging context.
Follow [download and signature verification](../releases/v1.2.0.md#distribution)
in an empty directory. Stay in that directory for the install. Set
the shell variable `stage_context` to the approved name and select a pre-existing test namespace
in a private values file. The example expects that namespace to be called
`pilot`. Keep the file outside Git and never paste its contents into a ticket.

```bash
set -eu
ctx="${stage_context:?Set the reviewed staging context}"
kubectl --context "$ctx" get nodes -L kubernetes.io/arch
kubectl --context "$ctx" get namespace pilot
umask 077
test ! -e stage-values.yaml
token=$(openssl rand -hex 32)
printf 'dashboard:\n  token: "%s"\nagent:\n  watchNamespaces: [pilot]\n  fixNamespaces: []\n  mode: dry-run\n  nodeRemediation: false\n' "$token" > stage-values.yaml
unset token
helm install auto-agent ./auto-agent-1.2.0.tgz --kube-context "$ctx" \
  -n auto-agent --create-namespace -f stage-values.yaml --wait --timeout 5m
```

Expect Helm status `deployed`. Compare both running image IDs with the
verified digest and follow the [staging checks](../releases/v1.2.0.md#staging-checklist).

## Verify any installation

```bash
kubectl --context "$ctx" -n auto-agent rollout status deployment/auto-agent-controller --timeout=180s
kubectl --context "$ctx" -n auto-agent rollout status daemonset/auto-agent --timeout=180s
kubectl --context "$ctx" -n auto-agent get configmap auto-agent-config -o jsonpath='{.data.AUTO_MODE}{"\n"}'
kubectl --context "$ctx" -n auto-agent get pods -o custom-columns='NAME:.metadata.name,READY:.status.containerStatuses[*].ready,IMAGE:.status.containerStatuses[*].imageID'
```

Both rollouts must finish, the mode must read `dry-run` and the containers
must be ready. Stop if any check fails. See [troubleshooting](11-troubleshooting.md).
Use the same context for the [dashboard](../GUIDE.md#61-open-it).

## Upgrade, roll back or remove

First [inspect node state and compatibility](../GUIDE.md#45-upgrade-and-uninstall).
Record the known good revision and preserve private values. Check dry-run
again after each change. Rollbacks do not automatically undo workload changes.

**Helm.** Verify the new archive first. Set `ARCHIVE` to its path. Run
each operation separately. Roll back only to a reviewed dry-run revision
with compatible state. Check saved scope and approvals after rollback.

```bash
helm history auto-agent -n auto-agent --kube-context "$ctx"
helm upgrade auto-agent "${ARCHIVE:?Set verified archive}" -n auto-agent --kube-context "$ctx" -f stage-values.yaml --wait --timeout 5m
```

```bash
helm rollback auto-agent "${REVISION:?Set reviewed revision}" -n auto-agent --kube-context "$ctx" --wait --timeout 5m
```

```bash
helm uninstall auto-agent -n auto-agent --kube-context "$ctx"
```

Inspect the namespace, retained ledger, CRD, policies and Lease afterwards.
Keep shared resources until their owners confirm removal is safe.

**Script or manual lab.** Test a new or previous source revision by repeating
the chosen path on a fresh lab in a separate shell. Keep the working lab
until verification passes. To remove only the agent on a dedicated lab,
`bash deployment/teardown.sh --context "$ctx"` deletes the entire agent
namespace including credentials. It leaves the CRD, policies outside that
namespace and demo namespaces by default. To discard the whole disposable
lab, verify its name and run the following in its original shell. This
removes all lab workloads. The temporary directory remains on disk.

```bash
test "$ctx" = "kind-${name:?Missing lab name}" && test "$KUBECONFIG" = "$lab/config" &&
  kind delete cluster --name "$name" --kubeconfig "$KUBECONFIG"
```
