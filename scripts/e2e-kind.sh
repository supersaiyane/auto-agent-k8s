#!/bin/sh
# e2e-kind: install the agent in a kind cluster in dry-run mode, start a
# crashlooping pod in an allowlisted namespace, and prove two things:
#   1. the agent detected the crashloop (it appears in the agent log), and
#   2. the pod was not deleted (its UID is unchanged), because dry-run must
#      never write to the cluster (CLAUDE.md constraints 1 and 2).
#
# Needs docker, kind, kubectl and helm. KEEP=1 leaves the cluster running.
set -eu

CLUSTER="${CLUSTER:-auto-agent-e2e}"
IMAGE="auto-agent:e2e"
NS_AGENT="auto-agent"
NS_TEST="default"
WAIT_SECONDS="${WAIT_SECONDS:-240}"
# CHART lets a broken copy of the chart prove the RBAC check can fail.
CHART="${CHART:-charts/auto-agent}"
# The crasher policy also blocks deletion. Run make e2e-safety to test
# permitted dry-run and live repair independently of the policy refusal.
MODE="${MODE:-dry-run}"
# Time allowed after detection for a handler to act before the UID check.
SETTLE_SECONDS="${SETTLE_SECONDS:-30}"
CTX="kind-$CLUSTER"

log() { echo "e2e: $*"; }
fail() { echo "e2e: FAIL: $*"; exit 1; }

# Every check reaches the cluster through a port-forward to one of these
# local ports. If something already listens on one, the forward fails
# quietly and the checks talk to that instead (ISS-086), so stop first.
for p in 18080 18081 18089 18090 18091 18099 18100 18110 18120 18121; do
	if curl -s -m 1 -o /dev/null "http://127.0.0.1:$p/"; then
		fail "local port $p is already in use; stop whatever listens there (a port-forward?) and rerun"
	fi
done

# shellcheck source=scripts/e2e-cluster.sh
. "$(dirname "$0")/e2e-cluster.sh"
create_test_cluster

log "building and loading $IMAGE"
docker build -t "$IMAGE" .
kind load docker-image "$IMAGE" --name "$CLUSTER"

log "installing chart in $MODE mode"
helm upgrade --install auto-agent "$CHART" --kube-context "$CTX" -n "$NS_AGENT" --create-namespace \
	--set image.repository=auto-agent --set image.tag=e2e --set image.pullPolicy=Never \
	--set "agent.mode=$MODE" --set "agent.fixNamespaces={$NS_TEST}" \
	--set dashboard.token=e2e-token \
	--set "env[0].name=JOB_INTERVAL" --set "env[0].value=30s" \
	--set "env[1].name=QUOTA_INTERVAL" --set "env[1].value=40s" \
	--wait --timeout 180s

log "running the chart's own helm test (ISS-065: pinned image, admitted by the NetworkPolicy)"
# No --logs: the chart deletes a passed test pod (hook-succeeded), so its
# logs can be gone before helm reads them. The phase helm reports is the result.
helm test auto-agent --kube-context "$CTX" -n "$NS_AGENT" --timeout 120s > /tmp/e2e-helm-test.txt 2>&1 \
	|| { tail -20 /tmp/e2e-helm-test.txt; fail "helm test failed"; }
grep -Eq "Phase: +Succeeded" /tmp/e2e-helm-test.txt || { tail -20 /tmp/e2e-helm-test.txt; fail "helm test did not succeed"; }
log "helm test passed"

log "checking shared reservations under both service accounts (ISS-113)"
E2E_BUDGET_CONFIG="$KUBECONFIG" E2E_BUDGET_NS="$NS_AGENT" \
	go test -tags kindbudget -count=1 -run '^TestKindBudget$' ./internal/kube

budget_data() {
	kubectl --context "$CTX" -n "$NS_AGENT" get configmap auto-agent-budgets -o jsonpath='{.data.reservations\.json}'
}
INITIAL_BUDGET=$(budget_data)
[ -n "$INITIAL_BUDGET" ] || fail "shared reservation ledger is empty"

log "applying an AutoRemediationPolicy that turns off restarts for the crasher (ISS-037)"
kubectl --context "$CTX" apply -f - <<YAML
apiVersion: autoagent.io/v1alpha1
kind: AutoRemediationPolicy
metadata:
  name: crasher-no-restart
  namespace: $NS_TEST
spec:
  targetSelector:
    matchLabels:
      run: crasher
  actions:
    restartStuckPods: false
YAML
sleep 5

log "starting a crashlooping pod in $NS_TEST"
kubectl --context "$CTX" -n "$NS_TEST" delete pod crasher --ignore-not-found --wait
kubectl --context "$CTX" -n "$NS_TEST" run crasher --image=busybox:1.36 --restart=Always -- sh -c 'echo boom; exit 1'
UID_BEFORE=$(kubectl --context "$CTX" -n "$NS_TEST" get pod crasher -o jsonpath='{.metadata.uid}')
log "crasher uid $UID_BEFORE"

log "waiting up to ${WAIT_SECONDS}s for the agent to detect the crashloop"
deadline=$(( $(date +%s) + WAIT_SECONDS ))
detected=0
while [ "$(date +%s)" -lt "$deadline" ]; do
	if kubectl --context "$CTX" -n "$NS_AGENT" logs -l app=auto-agent --tail=-1 2>/dev/null | grep -q "crasher"; then
		detected=1
		break
	fi
	sleep 10
done

kubectl --context "$CTX" -n "$NS_AGENT" logs -l app=auto-agent --tail=-1 | grep -E "crasher|dry-run|DRY" | tail -20 || true
[ "$detected" = "1" ] || fail "agent never logged the crasher pod within ${WAIT_SECONDS}s"

log "detected; waiting ${SETTLE_SECONDS}s for any action to land"
sleep "$SETTLE_SECONDS"

UID_AFTER=$(kubectl --context "$CTX" -n "$NS_TEST" get pod crasher -o jsonpath='{.metadata.uid}' 2>/dev/null || echo "missing")
kubectl --context "$CTX" -n "$NS_TEST" get pod crasher -o wide || true
[ "$UID_BEFORE" = "$UID_AFTER" ] || fail "crasher was replaced or deleted in $MODE mode (uid $UID_BEFORE -> $UID_AFTER)"

log "crashloop detected, pod untouched in $MODE mode"

log "checking the dashboard API the way an operator reaches it (port-forward + curl)"
# ADR-001: the API lives on the controllers; node agents serve only probes.
CONTROLLERS=$(kubectl --context "$CTX" -n "$NS_AGENT" get pod -l app=auto-agent-controller -o jsonpath='{.items[*].metadata.name}')
AGENT_POD=${CONTROLLERS%% *}
NODE_POD=$(kubectl --context "$CTX" -n "$NS_AGENT" get pod -l app=auto-agent -o jsonpath='{.items[0].metadata.name}')
[ -n "$AGENT_POD" ] || fail "no controller pod"
[ -n "$NODE_POD" ] || fail "no node agent pod"
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$AGENT_POD" 18080:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
NO_TOKEN=$(code http://127.0.0.1:18080/api/status)
WITH_TOKEN=$(code -H 'Authorization: Bearer e2e-token' http://127.0.0.1:18080/api/status)
HEALTH=$(code http://127.0.0.1:18080/healthz)
KUBECTL=$(curl -s -H 'Authorization: Bearer e2e-token' -X POST -d '{"command":"get pods -n kube-system"}' http://127.0.0.1:18080/api/kubectl)
# Phase 15: the approval queue is served, and with no approvers it is empty;
# the dashboard can never approve.
APPROVALS=$(curl -s -H 'Authorization: Bearer e2e-token' http://127.0.0.1:18080/api/approvals)
APPROVE_POST=$(code -H 'Authorization: Bearer e2e-token' -X POST http://127.0.0.1:18080/api/approvals?id=x)
kill "$PF" 2>/dev/null || true
log "/api/approvals -> $APPROVALS; POST -> $APPROVE_POST"
[ "$APPROVALS" = "[]" ] || fail "/api/approvals with no approvers returned $APPROVALS, want []"
[ "$APPROVE_POST" = "405" ] || fail "POST /api/approvals returned $APPROVE_POST, want 405"
log "/api/status no token=$NO_TOKEN, with token=$WITH_TOKEN; /healthz=$HEALTH"
log "kubectl -n kube-system -> $KUBECTL"
[ "$NO_TOKEN" = "401" ] || fail "/api/status without token returned $NO_TOKEN, want 401"
[ "$WITH_TOKEN" = "200" ] || fail "/api/status with token returned $WITH_TOKEN, want 200"
[ "$HEALTH" = "200" ] || fail "/healthz returned $HEALTH, want 200"
echo "$KUBECTL" | grep -q "outside the watch scope" || fail "kubectl endpoint read kube-system"

for pod in "$AGENT_POD" "$NODE_POD"; do
	CHECK=$(kubectl --context "$CTX" -n "$NS_AGENT" exec "$pod" -c agent -- /auto-agent check-config 2>&1) \
		|| { echo "$CHECK" | tail -5; fail "check-config in $pod found keys the agent does not read (ISS-056)"; }
	echo "$CHECK" | grep -q "DASHBOARD_TOKEN=(set, redacted)" || [ "$pod" = "$NODE_POD" ] \
		|| fail "check-config in $pod did not redact the dashboard token"
	if echo "$CHECK" | grep -q "e2e-token"; then fail "check-config in $pod printed a secret"; fi
done
log "check-config: every key the chart sets is read, secrets redacted"

kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$NODE_POD" 18081:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
NODE_API=$(code -H 'Authorization: Bearer e2e-token' http://127.0.0.1:18081/api/status)
kill "$PF" 2>/dev/null || true
[ "$NODE_API" = "404" ] || fail "a node agent served /api/status ($NODE_API); only controllers may"

log "checking dry-run reports the policy refusal the gate would apply (ISS-081)"
FIRST=${CONTROLLERS%% *}
kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$FIRST" 18089:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
refused=0
for _ in 1 2 3 4 5 6 7 8 9 10 11 12; do
	if curl -s -H 'Authorization: Bearer e2e-token' "http://127.0.0.1:18089/api/events?limit=500" | grep -q "crasher-no-restart turns off pod restarts"; then
		refused=1
		break
	fi
	sleep 5
done
kill "$PF" 2>/dev/null || true
[ "$refused" = "1" ] || fail "dry-run did not report the crasher-no-restart policy refusal"
log "dry-run reports: blocked by CRD policy crasher-no-restart"

log "checking every controller shows the node agent's finding (ADR-001, PLAN-002 11.1)"
port=18090
for c in $CONTROLLERS; do
	kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$c" "$port:8080" >/dev/null 2>&1 &
	PF=$!
	sleep 3
	seen=0
	for _ in 1 2 3 4 5 6; do
		if curl -s -H 'Authorization: Bearer e2e-token' "http://127.0.0.1:$port/api/events?limit=500" | grep -q "crasher"; then
			seen=1
			break
		fi
		sleep 5
	done
	kill "$PF" 2>/dev/null || true
	[ "$seen" = "1" ] || fail "controller $c does not show the crasher finding from the node agent"
	log "controller $c shows the crasher finding"
	port=$((port + 1))
done

log "checking the history survives two leader changes in a row (ISS-059)"
# Deleting the leader also starts a replacement pod, which may win the lease;
# it must already hold the history. Two rounds make that case likely.
for round in 1 2; do
	LEADER=$(kubectl --context "$CTX" -n "$NS_AGENT" get lease auto-agent-leader -o jsonpath='{.spec.holderIdentity}')
	[ -n "$LEADER" ] || fail "no lease holder"
	kubectl --context "$CTX" -n "$NS_AGENT" delete pod "$LEADER" --wait=false >/dev/null
	deadline=$(( $(date +%s) + 90 ))
	NEW_LEADER="$LEADER"
	while [ "$(date +%s)" -lt "$deadline" ]; do
		NEW_LEADER=$(kubectl --context "$CTX" -n "$NS_AGENT" get lease auto-agent-leader -o jsonpath='{.spec.holderIdentity}')
		[ -n "$NEW_LEADER" ] && [ "$NEW_LEADER" != "$LEADER" ] && break
		sleep 3
	done
	[ "$NEW_LEADER" != "$LEADER" ] || fail "round $round: no controller took over after $LEADER was deleted"
	kubectl --context "$CTX" -n "$NS_AGENT" wait --for=condition=Ready "pod/$NEW_LEADER" --timeout=90s >/dev/null
	log "round $round: leader moved from $LEADER to $NEW_LEADER"
	kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$NEW_LEADER" 18099:8080 >/dev/null 2>&1 &
	PF=$!
	sleep 3
	HISTORY=$(curl -s -H 'Authorization: Bearer e2e-token' "http://127.0.0.1:18099/api/events?limit=500")
	kill "$PF" 2>/dev/null || true
	echo "$HISTORY" | grep -q "crasher" || fail "round $round: the new leader $NEW_LEADER lost the crasher finding"
	log "round $round: new leader $NEW_LEADER still shows the crasher finding"
	# Let the replacement controller start and backfill before the next round.
	kubectl --context "$CTX" -n "$NS_AGENT" rollout status deployment/auto-agent-controller --timeout=120s >/dev/null
done
AGENT_POD="$NEW_LEADER"

log "checking the fix scope set from the dashboard (ADR-002, PLAN-002 11.8)"
kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$AGENT_POD" 18100:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
SCOPE_URL=http://127.0.0.1:18100/api/scope
put_scope() { curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer e2e-token' -X PUT -d "$1" "$SCOPE_URL"; }
scope_json() { curl -s -H 'Authorization: Bearer e2e-token' "$SCOPE_URL"; }
scope_data() { kubectl --context "$CTX" -n "$NS_AGENT" get configmap auto-agent-scope -o jsonpath='{.data}' 2>/dev/null || echo missing; }
# every agent pod logs the scope it applies; wait until all show want
wait_scope_log() {
	want="$1"
	deadline=$(( $(date +%s) + 60 ))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		ok=1
		for pod in $(kubectl --context "$CTX" -n "$NS_AGENT" get pod -l 'app in (auto-agent,auto-agent-controller)' -o jsonpath='{.items[*].metadata.name}'); do
			last=$(kubectl --context "$CTX" -n "$NS_AGENT" logs "$pod" -c agent --tail=-1 | grep "policy: fix scope is now" | tail -1)
			case "$last" in *"$want"*) ;; *) ok=0 ;; esac
		done
		[ "$ok" = "1" ] && return 0
		sleep 3
	done
	return 1
}
scope_json | grep -q '"fixScope":\["default"\]' || fail "/api/scope does not start from the Helm list: $(scope_json)"
CODE=$(put_scope '{"fixNamespaces":["kube-public"],"confirm":["kube-public"]}')
[ "$CODE" = "400" ] || fail "enabling a namespace outside the ceiling returned $CODE, want 400"
CODE=$(put_scope '{"fixNamespaces":[],"confirm":[]}')
[ "$CODE" = "204" ] || fail "narrowing the fix scope returned $CODE, want 204"
scope_data | grep -q '"fixNamespaces":""' || fail "auto-agent-scope does not hold the empty choice: $(scope_data)"
wait_scope_log "is now [] (dashboard choice: true)" || fail "not every controller and node agent applied the dashboard choice"
log "every controller and node agent applied the empty fix scope"
helm upgrade auto-agent "$CHART" --kube-context "$CTX" -n "$NS_AGENT" --reuse-values --wait --timeout 180s >/dev/null
scope_data | grep -q '"fixNamespaces":""' || fail "a Helm upgrade changed the dashboard choice: $(scope_data)"
scope_json | grep -q '"choice":\[\]' || fail "after a Helm upgrade /api/scope lost the choice: $(scope_json)"
[ "$(budget_data)" = "$INITIAL_BUDGET" ] || fail "leader changes or upgrade lost policy reservations"
log "a Helm upgrade kept the dashboard choice and policy reservations"
curl -s -H 'Authorization: Bearer e2e-token' "http://127.0.0.1:18100/api/events?limit=500&type=audit" | grep -q 'set_fix_scope' \
	|| fail "the scope change is not in the audit log"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer e2e-token' -X DELETE "$SCOPE_URL")
[ "$CODE" = "204" ] || fail "returning to the Helm values returned $CODE, want 204"
if scope_data | grep -q fixNamespaces; then fail "returning to Helm left a choice: $(scope_data)"; fi
wait_scope_log "is now [default] (dashboard choice: false)" || fail "not every agent returned to the Helm list"
kill "$PF" 2>/dev/null || true
log "scope: ceiling enforced, choice applied by every agent, kept across a Helm upgrade, audited, cleared"

log "checking config reload (PLAN-002 Part A): dry-run records, fix mode restarts once"
k() { kubectl --context "$CTX" "$@"; }
k -n "$NS_TEST" create configmap reload-demo --from-literal=level=info >/dev/null
k -n "$NS_TEST" create deployment reload-demo --image=busybox:1.36 -- sh -c 'sleep 3600' >/dev/null
k -n "$NS_TEST" set env deployment/reload-demo --from=configmap/reload-demo --keys=level >/dev/null
k -n "$NS_TEST" rollout status deployment/reload-demo --timeout=120s >/dev/null
edit3() { for v in a b c; do k -n "$NS_TEST" patch configmap reload-demo --type merge -p "{\"data\":{\"level\":\"$1-$v\"}}" >/dev/null; sleep 1; done; }
rs_count() { k -n "$NS_TEST" get rs -l app=reload-demo --no-headers 2>/dev/null | wc -l | tr -d ' '; }
POD_BEFORE=$(k -n "$NS_TEST" get pod -l app=reload-demo -o jsonpath='{.items[0].metadata.uid}')
RS_BEFORE=$(rs_count)
kubectl --context "$CTX" -n "$NS_AGENT" port-forward "pod/$AGENT_POD" 18110:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
reloads() { curl -s -H 'Authorization: Bearer e2e-token' http://127.0.0.1:18110/api/reloads; }
edit3 dry
sleep 25
DRY=$(reloads)
echo "$DRY" | grep -q '"workload":"deployment/reload-demo","result":"simulated"' || fail "dry-run did not record the reload: $DRY"
[ "$(echo "$DRY" | grep -o '"object":"configmap/reload-demo"' | wc -l | tr -d ' ')" = "1" ] || fail "three quick edits gave more than one reload: $DRY"
[ "$(k -n "$NS_TEST" get pod -l app=reload-demo -o jsonpath='{.items[0].metadata.uid}')" = "$POD_BEFORE" ] || fail "dry-run restarted the pod"
log "dry-run: one simulated reload for three edits, pod untouched"
k -n "$NS_AGENT" patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"fix"}}' >/dev/null
sleep 10
edit3 fix
sleep 30
FIX=$(reloads)
kill "$PF" 2>/dev/null || true
k -n "$NS_AGENT" patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"dry-run"}}' >/dev/null
echo "$FIX" | grep -q '"workload":"deployment/reload-demo","result":"restarted"' || fail "fix mode did not restart the workload: $FIX"
[ "$(rs_count)" = "$((RS_BEFORE + 1))" ] || fail "fix mode rolled the Deployment $(( $(rs_count) - RS_BEFORE )) times for three quick edits, want 1"
log "fix mode: three quick edits, one restart"

log "checking approvals survive a leader change (ISS-078, PLAN-004 phase 1)"
# Test values for this throwaway cluster only.
APPROVER_ID="UE2E"
SIGNING_SECRET="e2e-signing-secret"
helm upgrade auto-agent "$CHART" --kube-context "$CTX" -n "$NS_AGENT" --reuse-values \
	--set "approvals.groups={slack:$APPROVER_ID}" --set "slack.signingSecret=$SIGNING_SECRET" --wait --timeout 180s >/dev/null
k -n "$NS_AGENT" rollout restart deployment/auto-agent-controller >/dev/null
k -n "$NS_AGENT" rollout status deployment/auto-agent-controller --timeout 120s >/dev/null
k -n "$NS_AGENT" patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"fix"}}' >/dev/null
create_missed_cron() {
cron=$1
k -n "$NS_TEST" create cronjob "$cron" --image=busybox:1.36 --schedule='0 0 1 1 *' -- sh -c 'echo ran' >/dev/null
CJ_UID=$(k -n "$NS_TEST" get cronjob "$cron" -o jsonpath='{.metadata.uid}')
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)
k apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Event
metadata:
  name: ${cron}.missed
  namespace: $NS_TEST
involvedObject:
  apiVersion: batch/v1
  kind: CronJob
  name: $cron
  namespace: $NS_TEST
  uid: $CJ_UID
reason: MissSchedule
message: "Missed scheduled time to start a job (e2e)"
type: Warning
firstTimestamp: $NOW
lastTimestamp: $NOW
count: 1
source:
  component: cronjob-controller
YAML
}
for name in approve-demo approve-stale approve-revoked; do create_missed_cron "$name"; done
leader() { k -n "$NS_AGENT" get lease auto-agent-leader -o jsonpath='{.spec.holderIdentity}'; }
# After the restart the lease can still name a pod that is shutting down;
# wait for a holder that is a Ready pod.
ready_leader() {
	deadline=$(( $(date +%s) + 120 ))
	while [ "$(date +%s)" -lt "$deadline" ]; do
		h=$(leader)
		if [ -n "$h" ] && k -n "$NS_AGENT" wait --for=condition=Ready "pod/$h" --timeout=5s >/dev/null 2>&1; then
			echo "$h"
			return 0
		fi
		sleep 3
	done
	return 1
}
LEADER=$(ready_leader) || fail "no Ready lease holder after the controller restart"
k -n "$NS_AGENT" port-forward "pod/$LEADER" 18120:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
pending_id() {
 curl -s -H 'Authorization: Bearer e2e-token' "http://127.0.0.1:${2:-18120}/api/approvals" \
  | python3 -c '
import json, sys
try:
    items = json.load(sys.stdin)
except ValueError:
    items = []
print(next((a["id"] for a in items if a["workload"] == "cronjob/"+sys.argv[1] and a["state"] == "pending"), ""))' "$1"
}
APPROVAL_ID=""
STALE_ID=""
REVOKED_ID=""
deadline=$(( $(date +%s) + 120 ))
while [ "$(date +%s)" -lt "$deadline" ]; do
 APPROVAL_ID=$(pending_id approve-demo)
 STALE_ID=$(pending_id approve-stale)
 REVOKED_ID=$(pending_id approve-revoked)
 if [ -n "$APPROVAL_ID" ] && [ -n "$STALE_ID" ] && [ -n "$REVOKED_ID" ]; then break; fi
 sleep 5
done
kill "$PF" 2>/dev/null || true
if [ -z "$APPROVAL_ID" ] || [ -z "$STALE_ID" ] || [ -z "$REVOKED_ID" ]; then fail "missing CronJob approval within 120s"; fi
k -n "$NS_TEST" delete cronjob approve-stale --wait >/dev/null
k -n "$NS_TEST" create cronjob approve-stale --image=busybox:1.36 --schedule='0 0 1 1 *' -- sh -c 'echo replacement' >/dev/null
STORED=$(k -n "$NS_AGENT" get configmap auto-agent-approvals -o jsonpath='{.data.queue\.json}')
echo "$STORED" | grep -q "\"id\":\"$APPROVAL_ID\"" || fail "approval $APPROVAL_ID is not in the auto-agent-approvals ConfigMap: $STORED"
log "approval $APPROVAL_ID queued by $LEADER and stored in the ConfigMap"

k -n "$NS_AGENT" delete pod "$LEADER" --wait=false >/dev/null
NEW_LEADER="$LEADER"
deadline=$(( $(date +%s) + 90 ))
while [ "$(date +%s)" -lt "$deadline" ]; do
	NEW_LEADER=$(leader)
	[ -n "$NEW_LEADER" ] && [ "$NEW_LEADER" != "$LEADER" ] && break
	sleep 3
done
[ "$NEW_LEADER" != "$LEADER" ] || fail "no controller took over after $LEADER was deleted"
k -n "$NS_AGENT" wait --for=condition=Ready "pod/$NEW_LEADER" --timeout=90s >/dev/null
k -n "$NS_AGENT" port-forward "pod/$NEW_LEADER" 18121:8080 >/dev/null 2>&1 &
PF=$!
sleep 3
AFTER=$(curl -s -H 'Authorization: Bearer e2e-token' http://127.0.0.1:18121/api/approvals)
echo "$AFTER" | grep -q "\"id\":\"$APPROVAL_ID\"" || { kill "$PF"; fail "new leader $NEW_LEADER lost approval $APPROVAL_ID: $AFTER"; }
log "leader moved from $LEADER to $NEW_LEADER; approval $APPROVAL_ID is still pending"

# A signed Slack Approve press, exactly as Slack sends it.
slack_press() {
	# Pass the target explicitly. macOS sh retains assignments prefixed to functions.
	PAYLOAD="{\"type\":\"block_actions\",\"user\":{\"id\":\"$APPROVER_ID\",\"username\":\"e2e\"},\"actions\":[{\"action_id\":\"approve_fix\",\"value\":\"${1:?missing approval ID}\"}]}"
	BODY="payload=$(printf '%s' "$PAYLOAD" | python3 -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.stdin.read(), safe=""))')"
	TS=$(date +%s)
	SIG="v0=$(printf 'v0:%s:%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$SIGNING_SECRET" | sed 's/^.* //')"
	curl -s -X POST -H 'Content-Type: application/x-www-form-urlencoded' \
		-H "X-Slack-Request-Timestamp: $TS" -H "X-Slack-Signature: $SIG" --data-binary "$BODY" \
		http://127.0.0.1:18121/api/slack/actions
}
jobs_made() { k -n "$NS_TEST" get jobs --no-headers 2>/dev/null | grep -c '^approve-demo-manual-' || true; }
# TEST-02: revoke writes after the proposal survives a leadership change.
SCOPE_URL=http://127.0.0.1:18121/api/scope
[ "$(put_scope '{"fixNamespaces":[],"confirm":[]}')" = 204 ] || fail "cannot revoke approval scope"
wait_scope_log "is now [] (dashboard choice: true)" || fail "scope revocation did not converge"
slack_press "$REVOKED_ID" >/dev/null
curl -fsS -H 'Authorization: Bearer e2e-token' 'http://127.0.0.1:18121/api/events?limit=500&type=audit' |
  python3 -c '
import json,sys
sys.exit(0 if any(e.get("workload") == "cronjob/approve-revoked" and
    e.get("result") == "blocked" and "outside the fix scope" in e.get("message", "")
    for e in json.load(sys.stdin)) else 1)' || fail "missing scope denial audit"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer e2e-token' -X DELETE "$SCOPE_URL")
[ "$CODE" = 204 ] || fail "scope restoration failed"
wait_scope_log "is now [default] (dashboard choice: false)" || fail "scope restoration did not converge"
slack_press "$REVOKED_ID" >/dev/null
# A pending request from before revocation cannot prove new proposals work.
create_missed_cron approve-fresh
deadline=$(( $(date +%s) + 120 ))
FRESH_ID=""
while [ "$(date +%s)" -lt "$deadline" ]; do
 FRESH_ID=$(pending_id approve-fresh 18121)
 [ -n "$FRESH_ID" ] && break
 sleep 3
done
[ -n "$FRESH_ID" ] && [ "$FRESH_ID" != "$REVOKED_ID" ] || fail "no fresh approval after restoring scope"
FRESH_RESPONSE=$(slack_press "$FRESH_ID")
printf '%s' "$FRESH_RESPONSE" | grep -q 'started job approve-fresh-manual-' || fail "fresh approval did not apply"
slack_press "$FRESH_ID" >/dev/null
PRESS=$(slack_press "$APPROVAL_ID")
printf '%s' "$PRESS" | grep -q 'started job approve-demo-manual-' || fail "original approval did not start the demo Job"
sleep 3
FIRST=$(jobs_made)
REPLAY=$(slack_press "$APPROVAL_ID")
printf '%s' "$REPLAY" | grep -Fq "Approval $APPROVAL_ID was not applied: approval already decided" || fail "original replay was not refused"
sleep 3
SECOND=$(jobs_made)
STALE_RESPONSE=$(slack_press "$STALE_ID")
echo "$STALE_RESPONSE" | grep -q "approval target changed" || fail "replacement was not refused: $STALE_RESPONSE"
JOBS=$(k -n "$NS_TEST" get jobs -o name)
case "$JOBS" in *job.batch/approve-revoked-manual-*) fail "revoked approval created a job" ;; esac
case "$JOBS" in *job.batch/approve-stale-manual-*) fail "stale approval created a job" ;; esac
FRESH_COUNT=$(printf '%s\n' "$JOBS" | awk '/^job[.]batch\/approve-fresh-manual-/ {n++} END {print n+0}')
[ "$FRESH_COUNT" = 1 ] || fail "fresh approval and replay created $FRESH_COUNT jobs"
log "PASS TEST-02: scope denial audited, revoked replay refused, fresh approval created one job after restoration"
log "new leader refused the replaced CronJob (ISS-115)"
kill "$PF" 2>/dev/null || true
k -n "$NS_AGENT" patch configmap auto-agent-config --type merge -p '{"data":{"AUTO_MODE":"dry-run"}}' >/dev/null
log "approve -> $PRESS"
log "replay -> $REPLAY"
k -n "$NS_TEST" get jobs | grep -E 'NAME|approve-demo' || true
[ "$FIRST" = "1" ] || fail "the approved change made $FIRST jobs, want 1"
[ "$SECOND" = "1" ] || fail "a replayed approval made another job ($SECOND in all)"
STORED=$(k -n "$NS_AGENT" get configmap auto-agent-approvals -o jsonpath='{.data.queue\.json}')
echo "$STORED" | python3 -c "import json,sys; r=[a for a in json.load(sys.stdin) if a['id']=='$APPROVAL_ID'][0]; sys.exit(0 if (r['state'],r.get('by'),r.get('result'))==('approved','slack:$APPROVER_ID','applied') else 1)" \
	|| fail "stored approval is not approved and applied: $STORED"
k -n "$NS_TEST" delete cronjob approve-demo approve-stale approve-revoked approve-fresh >/dev/null   # its Jobs go with it (owner references)
log "approved on the new leader: one job made, the replay refused, the ConfigMap records who approved"
AGENT_POD="$NEW_LEADER"

log "checking the pods run non-root and RBAC covers every detector (ISS-009, ISS-010)"
for pod in "$AGENT_POD" "$NODE_POD"; do
	RUN_AS=$(kubectl --context "$CTX" -n "$NS_AGENT" get pod "$pod" -o jsonpath='{.spec.securityContext.runAsUser}')
	[ "$RUN_AS" = "65532" ] || fail "pod $pod runAsUser is '$RUN_AS', want 65532"
done
# JOB_INTERVAL=30s and QUOTA_INTERVAL=40s are set at install, so this wait
# covers at least two passes of every leader loop.
RBAC_SETTLE="${RBAC_SETTLE:-90}"
log "waiting ${RBAC_SETTLE}s for the leader loops to run every detector once"
sleep "$RBAC_SETTLE"
AGENT_LOGS=$(kubectl --context "$CTX" -n "$NS_AGENT" logs -l 'app in (auto-agent,auto-agent-controller)' -c agent --tail=-1 --prefix)
echo "$AGENT_LOGS" | grep -q "acquired leader lease" || fail "no controller acquired the leader lease"
echo "$AGENT_LOGS" | grep -q "netprobe: dns=true" || fail "node agents did not start the network probes (PLAN-002 phase 14)"
if echo "$AGENT_LOGS" | grep -q "DNSResolutionFailed"; then fail "a node agent could not resolve the API server's Service name on a healthy cluster"; fi
FORBIDDEN=$(echo "$AGENT_LOGS" | grep -i "forbidden" || true)
[ -z "$FORBIDDEN" ] || { echo "$FORBIDDEN" | head -10; fail "agent hit forbidden API reads: RBAC does not match the code"; }

log "turning on the admission webhook with a provided certificate (ISS-032)"
WH_DIR=$(mktemp -d)
WH_HOST="auto-agent-webhook.$NS_AGENT.svc"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -keyout "$WH_DIR/tls.key" -out "$WH_DIR/tls.crt" \
	-subj "/CN=$WH_HOST" -addext "subjectAltName=DNS:$WH_HOST" >/dev/null 2>&1 || fail "openssl could not make a certificate"
kubectl --context "$CTX" -n "$NS_AGENT" create secret tls auto-agent-webhook-tls --cert "$WH_DIR/tls.crt" --key "$WH_DIR/tls.key" >/dev/null
helm upgrade auto-agent "$CHART" --kube-context "$CTX" -n "$NS_AGENT" --reuse-values \
	--set webhook.enabled=true --set webhook.tls.certManager=false --set webhook.tls.secretName=auto-agent-webhook-tls \
	--set webhook.caBundle="$(base64 < "$WH_DIR/tls.crt" | tr -d '\n')" --wait --timeout 180s >/dev/null
kubectl --context "$CTX" -n "$NS_AGENT" rollout status deployment/auto-agent-controller --timeout 120s >/dev/null
DENIED=""
for _ in 1 2 3 4 5 6; do
	DENIED=$(kubectl --context "$CTX" -n "$NS_TEST" create deployment no-limits --image=busybox:1.36 --dry-run=server -o name 2>&1 || true)
	echo "$DENIED" | grep -q "\[auto-agent\]" && break
	sleep 5
done
echo "$DENIED" | grep -q "no resource limits" || fail "the webhook did not deny a Deployment without limits: $DENIED"
log "webhook served over TLS and denied: $(echo "$DENIED" | grep -o '\[auto-agent\][^"]*' | head -1)"

log "turning on the image mirror: the webhook rewrites allowlisted images (ISS-012)"
helm upgrade auto-agent "$CHART" --kube-context "$CTX" -n "$NS_AGENT" --reuse-values \
	--set images.mirror.enabled=true --set images.mirror.prefix=mirror.e2e.test/ \
	--set 'images.mirror.allowList={docker.io/library/}' --wait --timeout 180s >/dev/null
kubectl --context "$CTX" -n "$NS_AGENT" rollout status deployment/auto-agent-controller --timeout 120s >/dev/null
MIRRORED=""
for _ in 1 2 3 4 5 6; do
	MIRRORED=$(kubectl --context "$CTX" -n "$NS_TEST" run mirrored --image=busybox:1.36 --restart=Never \
		--dry-run=server -o jsonpath='{.spec.containers[0].image}' 2>&1 || true)
	[ "$MIRRORED" = "mirror.e2e.test/docker.io/library/busybox:1.36" ] && break
	sleep 5
done
[ "$MIRRORED" = "mirror.e2e.test/docker.io/library/busybox:1.36" ] || fail "the mirror did not rewrite busybox:1.36: got $MIRRORED"
OTHER=$(kubectl --context "$CTX" -n "$NS_TEST" run unmirrored --image=registry.k8s.io/pause:3.9 --restart=Never \
	--dry-run=server -o jsonpath='{.spec.containers[0].image}' 2>&1 || true)
[ "$OTHER" = "registry.k8s.io/pause:3.9" ] || fail "the mirror rewrote an image outside its allowlist: $OTHER"
log "mirror rewrote busybox:1.36 to $MIRRORED and left registry.k8s.io alone"

log "PASS: dry-run untouched, API requires token, kubectl scoped, fix scope from the dashboard, config reload, network probes, node findings on every controller, history kept across two leader changes, approvals kept across a leader change, non-root, RBAC complete, admission webhook over TLS, image mirror"
