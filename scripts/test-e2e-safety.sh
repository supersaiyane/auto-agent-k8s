#!/bin/sh
# Test shell orchestration and failure propagation without a cluster.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export PATH="$tmp:$PATH" TRACE="$tmp/trace" CLUSTER=demo KEEP=0
cat > "$tmp/kind" <<'STUB'
#!/bin/sh
echo "$*" >> "$TRACE"
case "$1 $2" in
  'get clusters'|'load docker-image'|'delete cluster') ;;
  'create cluster') echo certificate-authority-data: demo > "$KUBECONFIG" ;;
  'get kubeconfig') echo certificate-authority-data: demo ;;
  *) exit 1 ;;
esac
STUB
cat > "$tmp/kubectl" <<'STUB'
#!/bin/sh
echo "$*" >> "$TRACE"
case "$*" in
  *'port-forward '*)
    echo 'Forwarding from 127.0.0.1:18761 -> 8080'
    exec sleep 60 ;;
  *'get namespace review-fixture'*) echo demo-uid ;;
  *'apply -f -') cat >/dev/null ;;
esac
STUB
cat > "$tmp/go" <<'STUB'
#!/bin/sh
[ "$1 $2 $3 $4 $5" = 'test -c -tags kindsafety -o' ] || exit 1
cat > "$6" <<'CHECK'
#!/bin/sh
if [ "$1" = -test.list ]; then echo TestKindSafetyEvidence; echo TestKindReview; exit 0; fi
[ "$SAFETY_PORT" = 18761 ] || exit 1
echo "check $SAFETY_CASE" >> "$TRACE"
[ "$SAFETY_CASE" != "$FAIL_CASE" ]
CHECK
chmod +x "$6"
STUB
for cmd in helm docker; do
  cat > "$tmp/$cmd" <<'STUB'
#!/bin/sh
echo "$*" >> "$TRACE"
STUB
done
chmod +x "$tmp"/*
run_case() {
  : > "$TRACE"
  CASE=$1 FAIL_CASE=$2 "${TEST_SHELL:-sh}" scripts/e2e-safety.sh > "$tmp/out" 2>&1
}
run_case all none || { cat "$tmp/out"; exit 1; }
[ "$(grep '^check ' "$TRACE")" = "check dry-run
check policy
check scope
check repair
check rbac
check corrupt
check missing" ]
grep -q 'agent.mode=dry-run' "$TRACE"
grep -q 'rollout restart ds/auto-agent' "$TRACE"
[ "$(tail -1 "$TRACE")" = 'delete cluster --name demo' ]
run_case review none
[ "$(grep '^check ' "$TRACE")" = "check review" ]
grep -q 'agent.mode=dry-run' "$TRACE"
[ "$(tail -1 "$TRACE")" = 'delete cluster --name demo' ]
if run_case review review; then echo "review failure was masked"; exit 1; fi
[ "$(tail -1 "$TRACE")" = 'delete cluster --name demo' ]
run_case repair none
[ "$(grep '^check ' "$TRACE")" = "check repair" ]
grep -q 'agent.mode=fix' "$TRACE"
if run_case all policy; then echo "test failure was masked"; exit 1; fi
[ "$(grep '^check ' "$TRACE")" = "check dry-run
check policy" ]
[ "$(tail -1 "$TRACE")" = 'delete cluster --name demo' ]
if run_case typo none || [ -s "$TRACE" ]; then echo "unknown CASE reached kind"; exit 1; fi
echo "PASS: selected case, full sequence, abort, cleanup and invalid input"
