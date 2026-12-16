#!/bin/sh
# All writes target a new, private kind cluster.
set -eu
CLUSTER=${CLUSTER:-auto-agent-reloader}
selected=${CASE:-all}
log() { echo "reloader: $*"; }
fail() { echo "reloader: $*" >&2; exit 1; }
case "$selected" in all|remaining|REL-0[1-9]|REL-10) ;; *) fail "unknown CASE=$selected" ;; esac
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster
ctx="kind-$CLUSTER"
docker build -t auto-agent:reloader .
kind load docker-image auto-agent:reloader --name "$CLUSTER"
kubectl --context "$ctx" create namespace reload-test
TRIAL_UID=$(kubectl --context "$ctx" get namespace reload-test -o jsonpath='{.metadata.uid}')
export TRIAL_UID
install_agent() {
  secrets=$1
  shift
  case "$selected" in REL-10|REL-05|remaining|all)
    set -- --set slack.webhookUrl=http://alert-sink.reload-test:8081/ --set 'networkPolicy.allowFromNamespaces={reload-test}'
    ;;
  esac
  # Isolate stalled reloads from the independent automatic rollback scan.
  helm upgrade --install auto-agent charts/auto-agent --kube-context "$ctx" \
    -n auto-agent --create-namespace --wait --timeout 5m \
    --set image.repository=auto-agent --set image.tag=reloader --set image.pullPolicy=Never \
    --set loops.jobInterval=1h --set agent.mode=fix --set agent.nodeRemediation=false --set agent.maxActionsPer10m=100 \
    --set 'agent.fixNamespaces={reload-test}' --set 'agent.watchNamespaces={reload-test}' \
    --set reload.enabled=true --set "reload.secrets=$secrets" --set reload.debounce=10s \
    --set dashboard.token=demo-reload "$@"
  kubectl --context "$ctx" -n auto-agent rollout restart deployment/auto-agent-controller
  kubectl --context "$ctx" -n auto-agent rollout status deployment/auto-agent-controller --timeout=180s
}
run_case() {
  log "checking $1"
  python3 -B scripts/reloader_cases.py "$ctx" "$1" || return $?
  log "PASS $1"
}
if [ "$selected" = all ] || [ "$selected" = REL-04 ]; then
  install_agent false
  run_case REL-04
  [ "$selected" = all ] || exit 0
fi
install_agent true
if [ "$selected" = remaining ]; then
  status=0
  for scenario in REL-10 REL-05 REL-08 REL-06; do
    run_case "$scenario" || { status=$?; log "FAIL $scenario"; }
  done
  exit "$status"
fi
for scenario in REL-01 REL-02 REL-03 REL-07 REL-09 REL-10 REL-05 REL-08 REL-06; do
  if [ "$selected" = all ] || [ "$selected" = "$scenario" ]; then run_case "$scenario"; fi
done
