#!/bin/sh
set -eu
CLUSTER=${CLUSTER:-auto-agent-recovery}
log() { echo "recovery: $*"; }
fail() { log "$*" >&2; exit 1; }
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
timeout=3m
case "${1:-recovery}" in
    recovery) test_name=TestKindRecovery ;;
    rollback) test_name=TestKindRollback ;;
    delivery) test_name=TestKindDelivery; timeout=4m ;;
    pvc) test_name=TestKindPVC; timeout=9m ;;
    *) fail "unknown recovery case" ;;
esac
create_test_cluster
k() { kubectl --context "kind-$CLUSTER" --namespace recovery-fixture --request-timeout=120s "$@"; }
uid=$(kubectl --context "kind-$CLUSTER" --request-timeout=30s create namespace recovery-fixture -o jsonpath='{.metadata.uid}')
[ -n "$uid" ] || fail "missing fixture UID"
go test -race -tags kindsafety -c -o "$test_dir/recovery" ./internal/kube
"$test_dir/recovery" -test.list "^$test_name$" | grep -qx "$test_name" || fail "missing recovery test"
if [ "$test_name" = TestKindRollback ]; then
    k create rolebinding rollback-reader --clusterrole=view --user=rollback-reader
    k create -f - <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
spec:
  replicas: 1
  selector:
    matchLabels:
      app: api
  template:
    metadata:
      labels:
        app: api
        build: stable
    spec:
      containers:
        - name: api
          image: busybox:1.36
          command: ["sleep", "3600"]
YAML
    k rollout status deployment/api --timeout=100s
    k patch deployment api --type=strategic -p '{"spec":{"progressDeadlineSeconds":12,"template":{"metadata":{"labels":{"build":"broken"}},"spec":{"containers":[{"name":"api","image":"invalid.local/fixture:missing","imagePullPolicy":"Never"}]}}}}'
fi
RECOVERY_CLUSTER="$CLUSTER" RECOVERY_UID="$uid" "$test_dir/recovery" -test.run "^$test_name$" -test.v -test.timeout="$timeout"
if [ "$test_name" = TestKindRollback ]; then
    k rollout status deployment/api --timeout=90s
    state=$(k get deployment api -o jsonpath='{.spec.template.metadata.labels.build}/{.status.readyReplicas}/{.status.updatedReplicas}/{.status.availableReplicas}')
    [ "$state" = stable/1/1/1 ] || fail "unexpected deployment state $state"
    log "restored Deployment $state"
fi
log "PASS"
