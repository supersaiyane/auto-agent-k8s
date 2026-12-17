#!/bin/sh
# PLAN-008. Only the disposable cluster created below receives fault injection.
set -eu
CLUSTER=${CLUSTER:-auto-agent-safety}
selected=${CASE:-all}
log() { echo "safety: $*"; }
fail() { echo "safety: FAIL: $*" >&2; exit 1; }
case "$selected" in
  all|review|dry-run|policy|scope|repair|rbac|corrupt|missing) ;;
  *) fail "unknown CASE=$selected" ;;
esac

# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster
k() { kubectl --context "kind-$CLUSTER" --request-timeout=30s "$@"; }
image=auto-agent:safety
docker build -t "$image" .
kind load docker-image "$image" --name "$CLUSTER"
go test -c -tags kindsafety -o "$test_dir/check" ./internal/kube
"$test_dir/check" -test.list '^TestKindSafetyEvidence$' | grep -qx TestKindSafetyEvidence || fail "missing live test"
k create namespace outside
k create namespace denied
k apply -f charts/auto-agent/crds/
k wait --for=condition=Established crd/autoremediationpolicies.autoagent.io --timeout=60s
# Install selectors before the first informer sync. Only disposable fixtures match.
k apply -f - <<'POLICIES'
apiVersion: autoagent.io/v1alpha1
kind: AutoRemediationPolicy
metadata: {name: no-restart, namespace: default}
spec:
  targetSelector:
    matchLabels: {scenario: policy}
  actions: {restartStuckPods: false}
---
apiVersion: autoagent.io/v1alpha1
kind: AutoRemediationPolicy
metadata: {name: capped, namespace: default}
spec:
  targetSelector:
    matchLabels: {scenario: capped}
  safety: {maxActionsPerHour: 1}
POLICIES

mode=fix
case "$selected" in all|review|dry-run) mode=dry-run ;; esac
helm install auto-agent charts/auto-agent --kube-context "kind-$CLUSTER" \
  -n auto-agent --create-namespace --skip-crds --wait --timeout 5m \
  --set image.repository=auto-agent --set image.tag=safety --set image.pullPolicy=Never \
  --set "agent.mode=$mode" --set 'agent.fixNamespaces={default,denied}' \
  --set 'agent.watchNamespaces={default,denied,outside}' \
  --set agent.nodeRemediation=false --set dashboard.token=e2e-safety
kubectl --context "kind-$CLUSTER" -n auto-agent rollout status ds/auto-agent --timeout=180s

# A private ephemeral port avoids talking to a stale port-forward.
(
  kubectl --context "kind-$CLUSTER" -n auto-agent port-forward deployment/auto-agent-controller \
    --address=127.0.0.1 :8080 >"$test_dir/forward" 2>&1 &
  pf=$!
  trap 'kill "$pf" 2>/dev/null || true; wait "$pf" 2>/dev/null || true' EXIT
  deadline=$(( $(date +%s) + 30 ))
  while :; do
    port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) -> 8080.*/\1/p' "$test_dir/forward")
    [ -n "$port" ] && break
    kill -0 "$pf" 2>/dev/null && [ "$(date +%s)" -lt "$deadline" ] || { cat "$test_dir/forward"; fail "port-forward unavailable"; }
    sleep 1
  done
  if [ "$selected" = review ]; then
    "$test_dir/check" -test.list '^TestKindReview$' | grep -qx TestKindReview || fail "missing review test"
    k create namespace review-fixture
    uid=$(k get namespace review-fixture -o jsonpath='{.metadata.uid}')
    [ -n "$uid" ] || fail "missing review fixture identity"
    REVIEW_UID="$uid" REVIEW_CLUSTER="$CLUSTER" SAFETY_PORT="$port" SAFETY_CASE=review \
      "$test_dir/check" -test.run '^TestKindReview$' -test.v -test.timeout=3m
    log "PASS review"
    exit 0
  fi
  for scenario in dry-run policy scope repair rbac corrupt missing; do
    [ "$selected" = all ] || [ "$selected" = "$scenario" ] || continue
    log "running $scenario"
    ns=default
    selector=$scenario
    case "$scenario" in
      dry-run) selector=capped ;;
      scope) ns=outside ;;
      rbac)
        ns=denied
        k -n denied delete rolebinding auto-agent-node-write
        ;;
      corrupt)
        selector=capped
        k -n auto-agent patch configmap auto-agent-budgets --type=merge -p '{"data":{"reservations.json":"invalid"}}'
        ;;
      missing)
        selector=capped
        k -n auto-agent delete configmap auto-agent-budgets
        ;;
    esac
    k -n "$ns" run "safety-$scenario" --image=busybox:1.36 --restart=Always \
       --labels="scenario=$selector" -o json -- sh -c 'exit 1' > "$test_dir/pod.json"
    SAFETY_CASE="$scenario" SAFETY_POD="$test_dir/pod.json" SAFETY_PORT="$port" \
      "$test_dir/check" -test.run '^TestKindSafetyEvidence$' -test.v -test.timeout=5m
    if [ "$scenario" != repair ]; then
      k -n "$ns" delete pod "safety-$scenario" --wait --timeout=25s
    fi
    if [ "$scenario" = dry-run ] && [ "$selected" = all ]; then
      # Remove the preview fixture before enabling writes. Restart the watcher
      # to load fix mode and policy selectors without an arbitrary sleep.
      k -n auto-agent patch configmap auto-agent-config --type=merge -p '{"data":{"AUTO_MODE":"fix"}}'
      k -n auto-agent rollout restart ds/auto-agent
      kubectl --context "kind-$CLUSTER" -n auto-agent rollout status ds/auto-agent --timeout=180s
    fi
    log "PASS $scenario"
  done
)
