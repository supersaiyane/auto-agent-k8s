#!/bin/sh
# Exercise the real entry points without reaching Docker or Kubernetes.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export TRACE="$tmp/trace" CLUSTER=demo
cat > "$tmp/kind" <<'STUB'
#!/bin/sh
set -eu
echo "$*" >> "$TRACE"
case "$1 $2" in
  'get clusters')
    case "$SCENARIO" in
      collision) echo demo ;;
      unavailable) exit 1 ;;
      *) echo demo-other ;;
    esac ;;
  'create cluster')
    [ "$SCENARIO" != failed-create ] || exit 1
    echo certificate-authority-data: original > "$KUBECONFIG" ;;
  'get kubeconfig')
    if [ "$SCENARIO" = replaced ]; then echo certificate-authority-data: replacement; else echo certificate-authority-data: original; fi ;;
  'delete cluster') [ "$SCENARIO" != failed-delete ] ;;
  *) exit 2 ;;
esac
STUB
printf '%s\n' '#!/bin/sh' 'exit 1' > "$tmp/curl"
for cmd in kubectl docker helm; do
  cat > "$tmp/$cmd" <<'STUB'
#!/bin/sh
echo downstream >> "$TRACE"
exit 17
STUB
done
chmod +x "$tmp"/*
export PATH="$tmp:$PATH"
errors=0
for script in scripts/e2e-kind.sh scripts/e2e-raw.sh scripts/e2e-safety.sh scripts/e2e-reloader.sh scripts/e2e-recovery.sh scripts/e2e-parallel-cluster.sh scripts/e2e-wiki.sh scripts/e2e-workload.sh; do
  for scenario in collision unavailable failed-create downstream keep replaced; do
    : > "$TRACE"
    echo untouched > "$tmp/user-config"
    keep=0
    if [ "$scenario" = keep ]; then keep=1; fi
    result=0
    CASE=all KEEP=$keep SCENARIO=$scenario KUBECONFIG="$tmp/user-config" "${TEST_SHELL:-sh}" "$script" > "$tmp/out" 2>&1 || result=$?
    expected='get clusters'
    case "$scenario" in
      collision|unavailable) ;;
      *) expected="$expected
create cluster --name demo --wait 120s" ;;
    esac
    case "$scenario" in
      downstream|keep|replaced) expected="$expected
downstream" ;;
    esac
    case "$scenario" in
      downstream|replaced) expected="$expected
get kubeconfig --name demo" ;;
    esac
    if [ "$scenario" = downstream ]; then expected="$expected
delete cluster --name demo"; fi
    if [ "$result" = 0 ] || [ "$(cat "$TRACE")" != "$expected" ] || [ "$(cat "$tmp/user-config")" != untouched ]; then
      echo "FAIL $script $scenario (exit $result)"
      cat "$TRACE" "$tmp/out"
      errors=$((errors + 1))
    fi
  done
done
# Exercise both creation paths without running a workload.
export TMP_CONFIG="$tmp/node config.yaml"
for scenario in success configured failed-delete; do
  : > "$TRACE"
  result=0
  KEEP=0 SCENARIO=$scenario KUBECONFIG="$tmp/user-config" "${TEST_SHELL:-sh}" -eu <<'RUN' || result=$?
. ./scripts/e2e-cluster.sh
log() { echo "$*"; }
fail() { echo "$*" >&2; exit 1; }
if [ "$SCENARIO" = configured ]; then
  create_test_cluster_with_config "$TMP_CONFIG"
else
  create_test_cluster
fi
RUN
  if [ "$scenario" = configured ]; then
    grep -Fx "create cluster --name demo --wait 120s --config $TMP_CONFIG" "$TRACE" >/dev/null
  fi
  expected_status=0
  if [ "$scenario" = failed-delete ]; then expected_status=1; fi
  if [ "$result" != "$expected_status" ] || [ "$(tail -n 1 "$TRACE")" != "delete cluster --name demo" ]; then
    echo "FAIL cleanup $scenario (exit $result)"
    errors=$((errors + 1))
  fi
done
[ "$errors" = 0 ] || exit 1
echo "PASS: all E2E entry points protect existing clusters and caller configuration"
