#!/bin/sh
set -eu
log() { echo "workload: $*"; }
fail() { log "$*" >&2; exit 1; }
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster
ctx="kind-$CLUSTER"
uid=$(kubectl --context "$ctx" create namespace mixed-test -o jsonpath='{.metadata.uid}')
[ -n "$uid" ] && [ "$(kubectl config current-context)" = "$ctx" ] || fail "unexpected cluster"
unset HELM_KUBEAPISERVER HELM_KUBETOKEN KUBERNETES_MASTER
kubectl get nodes -o custom-columns=NAME:.metadata.name,CPU:.status.capacity.cpu,MEMORY:.status.capacity.memory,ARCH:.status.nodeInfo.architecture
kind load docker-image "auto-agent:$TAG" --name "$CLUSTER"
helm install auto-agent charts/auto-agent --kube-context "$ctx" -n auto-agent --create-namespace \
    --set image.repository=auto-agent --set "image.tag=$TAG" --set image.pullPolicy=Never \
    --set agent.mode=dry-run --set agent.nodeRemediation=false --set dashboard.token=local-test \
    --wait --timeout 5m
MIXED_UID="$uid" python3 -Bu scripts/workload_lab.py
