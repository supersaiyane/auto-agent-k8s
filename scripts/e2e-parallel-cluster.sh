#!/bin/sh
set -eu
log() { echo "$CLUSTER: $*"; }
fail() { log "$*" >&2; exit 1; }
# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
case "$CLUSTER" in
  agent-scale-*)
    create_test_cluster_with_config "$RUN_DIR/nodes.yaml" ;;
  *) create_test_cluster ;;
esac
uid=$(kubectl --context "kind-$CLUSTER" create namespace parallel-fixture -o jsonpath='{.metadata.uid}')
[ -n "$uid" ] || fail "missing test namespace UID"
FIXTURE_UID="$uid" python3 -Bu scripts/e2e_parallel.py --worker "$1"
