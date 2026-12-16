#!/bin/sh
set -eu
CLUSTER=${CLUSTER:-auto-agent-recovery}
log() { echo "recovery: $*"; }
fail() { log "$*" >&2; exit 1; }
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster
uid=$(kubectl --context "kind-$CLUSTER" --request-timeout=30s create namespace recovery-fixture -o jsonpath='{.metadata.uid}')
[ -n "$uid" ] || fail "missing fixture UID"
go test -race -tags kindsafety -c -o "$test_dir/recovery" ./internal/kube
"$test_dir/recovery" -test.list '^TestKindRecovery$' | grep -qx TestKindRecovery || fail "missing recovery test"
RECOVERY_CLUSTER="$CLUSTER" RECOVERY_UID="$uid" "$test_dir/recovery" -test.run '^TestKindRecovery$' -test.v -test.timeout=3m
log "PASS"
