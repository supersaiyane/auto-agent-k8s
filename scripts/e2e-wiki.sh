#!/bin/sh
# Each invocation owns exactly one fresh lab.
set -eu
log() { echo "wiki: $*"; }
fail() { log "$*" >&2; exit 1; }
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster
ctx="kind-$CLUSTER"
uid=$(kubectl --context "$ctx" create namespace wiki-fixture -o jsonpath='{.metadata.uid}')
[ -n "$uid" ] && [ "$(kubectl config current-context)" = "$ctx" ] || fail "wrong lab"
export TMPDIR="$test_dir" HELM_KUBECONTEXT="$ctx"
unset HELM_KUBEAPISERVER HELM_KUBETOKEN KUBERNETES_MASTER
kubectl get nodes -L kubernetes.io/arch
kind load docker-image "auto-agent:$TAG" --name "$CLUSTER"
case "$1" in
    script)
        bash deployment/deploy.sh --context "$ctx" --image "auto-agent:$TAG" --no-port-forward ;;
    manual)
        kubectl apply -f deployment/00-namespace.yaml -f deployment/01-crds.yaml
        for ns in test1 test2 chaos; do kubectl create namespace "$ns"; done
        kubectl apply -f deployment/02-rbac.yaml -f deployment/03-config.yaml
        KUBECTL="kubectl --context $ctx" sh deployment/ensure-secret.sh auto-agent
        sed "s/auto-agent:latest/auto-agent:$TAG/g" deployment/04-agent.yaml > "$test_dir/agent.yaml"
        kubectl apply -f "$test_dir/agent.yaml" ;;
    helm)
        kubectl create namespace test1
        helm install auto-agent charts/auto-agent --kube-context "$ctx" -n auto-agent --create-namespace \
          --set image.repository=auto-agent --set "image.tag=$TAG" --set image.pullPolicy=Never \
          --set agent.mode=dry-run --set 'agent.fixNamespaces={test1}' --set agent.nodeRemediation=false \
          --set dashboard.token=wiki-local-fixture --wait --timeout 5m ;;
    *) fail "unknown path" ;;
esac
WIKI_UID="$uid" python3 -Bu scripts/wiki_lab.py
if [ "$1" = helm ]; then
    helm uninstall auto-agent -n auto-agent --kube-context "$ctx" --wait --timeout 180s
    kubectl get namespace auto-agent
    remaining=$(kubectl -n auto-agent get deploy,ds,secret,svc -o name)
    [ -z "$remaining" ] || fail "Helm resources remain: $remaining"
    kubectl -n auto-agent get cm,lease -o name
else
    bash deployment/teardown.sh --context "$ctx"
    kubectl wait --for=delete namespace/auto-agent --timeout=180s
    kubectl get namespace test2 chaos
fi
kubectl get crd autoremediationpolicies.autoagent.io
kubectl get namespace test1
log "$1 install, dry-run and teardown verified"
