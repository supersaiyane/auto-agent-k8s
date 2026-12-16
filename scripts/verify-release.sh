#!/bin/sh
# Verify the downloaded artifact in a fresh cluster with no image overrides.
set -eu
CLUSTER=auto-agent-release
log() { echo "release: $*"; }
fail() { echo "release: $*" >&2; exit 1; }
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
archive=${1:?chart archive required}
ref="ghcr.io/$GITHUB_REPOSITORY@$DIGEST"
cosign verify --certificate-identity "$GITHUB_SERVER_URL/$GITHUB_WORKFLOW_REF" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com "$ref" >/dev/null
create_test_cluster
helm install auto-agent "$archive" -n auto-agent --create-namespace --wait --timeout 5m
# Helm can return with a DaemonSet pod still inside maxUnavailable.
for workload in deployment/auto-agent-controller daemonset/auto-agent; do
  kubectl -n auto-agent rollout status "$workload" --timeout=180s
done
kubectl -n auto-agent wait --for=condition=Ready pods -l app.kubernetes.io/instance=auto-agent --timeout=120s
kubectl -n auto-agent get pods -l app.kubernetes.io/instance=auto-agent -o json > "$test_dir/pods.json"
python3 - "$ref" "$test_dir/pods.json" <<'PY'
import json
import sys

ref, path = sys.argv[1:]
roles = set()
with open(path) as stream:
    pods = json.load(stream)["items"]
for pod in pods:
    role = pod["metadata"]["labels"]["app.kubernetes.io/component"]
    agent, = [c for c in pod["spec"]["containers"] if c["name"] == "agent"]
    status, = [c for c in pod["status"]["containerStatuses"] if c["name"] == "agent"]
    image = status["imageID"].split("://")[-1]
    if not status["ready"] or agent["image"] != ref or image not in (ref, ref.split("@")[1]):
        raise SystemExit(f"{role} ready={status['ready']} spec={agent['image']} actual={image} expected={ref}")
    print(role, pod["metadata"]["name"], image)
    roles.add(role)
if roles != {"controller", "node"}:
    raise SystemExit(f"missing release roles: {roles}")
PY
