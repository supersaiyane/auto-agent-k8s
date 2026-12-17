"""Dry-run validation on the private agent-scale kind cluster only."""
import concurrent.futures
import json
import math
import os
import re
import subprocess
import sys
from datetime import datetime
import time
import urllib.request

PORT = int(os.environ.get("SCALE_PROXY_PORT", "18085"))
CLUSTER = os.environ.get("SCALE_CLUSTER", "agent-scale")
if not 1 <= PORT <= 65535 or not re.fullmatch(r"agent-scale(-[a-f0-9]{10})?", CLUSTER):
    raise SystemExit("invalid scale cluster or proxy port")
AGENT = "/api/v1/namespaces/auto-agent/pods"
PODS = "/api/v1/namespaces/scale-test/pods"
LEASE = "/apis/coordination.k8s.io/v1/namespaces/auto-agent/leases/auto-agent-leader"


def patch():
    spec = json.load(sys.stdin)["spec"]["template"]["spec"]
    env = spec["containers"][0]["env"]
    idx, = [i for i, v in enumerate(env) if v["name"] == "NODE_NAME"]
    env[idx:idx+1] = [dict(env[idx], name="SCALE_HOST"),
                      dict(name="NODE_NAME", value="load-$(SCALE_HOST)")]
    print(json.dumps([
        dict(op="add", path="/spec/template/spec/nodeSelector", value={"scale-host": "yes"}),
        dict(op="replace", path="/spec/template/spec/containers/0/env", value=env)]))


def api(path, method="GET", body=None, raw=False):
    data = json.dumps(body).encode() if body is not None else None
    mime = "application/merge-patch+json" if method == "PATCH" else "application/json"
    req = urllib.request.Request(f"http://127.0.0.1:{PORT}" + path, data,
                                 {"Content-Type": mime}, method=method)
    with urllib.request.urlopen(req, timeout=10) as r:
        return r.read().decode() if raw else json.load(r)


def create(i):
    name = f"load-{i}"
    spec = dict(nodeName="load-" + hosts[i % 2], automountServiceAccountToken=False,
                tolerations=[dict(operator="Exists")],
                containers=[dict(name="app", image="registry.k8s.io/pause:3.10")])
    pod = api(PODS, "POST", dict(apiVersion="v1", kind="Pod", metadata=dict(name=name), spec=spec))
    return name, (pod["metadata"]["uid"], pod["spec"])


def agents():
    items = api(AGENT + "?labelSelector=app.kubernetes.io%2Finstance%3Dauto-agent")["items"]
    return {p["metadata"]["name"]: p for p in items if not p["metadata"].get("deletionTimestamp")
            and any(c["name"] == "agent" and c["ready"] for c in p["status"].get("containerStatuses", []))}


def watcher_metrics(name):
    # Use the kubelet port-forward path, independent of pod ingress policy.
    with subprocess.Popen(["kubectl", "-n", "auto-agent", "port-forward", "pod/" + name,
                           "--address=127.0.0.1", ":8080"], stdout=subprocess.PIPE, text=True) as proc:
        try:
            line = proc.stdout.readline()
            port = re.search(r"127[.]0[.]0[.]1:(\d+)", line)
            if not port:
                raise RuntimeError(f"port-forward failed for {name}: {line}")
            with urllib.request.urlopen(f"http://127.0.0.1:{port[1]}/metrics", timeout=5) as r:
                values = [x for x in r.read().decode().splitlines() if x.startswith("auto_agent_watcher_")]
            if len(values) < 2:
                raise RuntimeError(f"missing watcher counters for {name}")
            print(name, [v for v in values if "_queue_seconds_" not in v])
            return values
        finally:
            proc.terminate()


def api_counts():
    samples = [line for line in api("/metrics", raw=True).splitlines()
               if line.startswith("apiserver_request_total{")]
    if not samples:
        raise RuntimeError("API request counters missing")
    return [sum(float(line.split()[-1]) for line in samples if field in line)
            for field in ("", 'code="429"')]


def log_time(stamp):
    # Python 3.9 needs exactly six fractional digits for RFC3339 microseconds.
    seconds, _, fraction = stamp.rstrip("Z").partition(".")
    return datetime.fromisoformat(seconds + "." + (fraction + "000000")[:6] + "+00:00").timestamp()


def check_clock(elapsed, wall):
    if abs(wall - elapsed) > 10:
        raise RuntimeError(f"clock discontinuity: active={elapsed:.1f}s wall={wall:.1f}s. Repeat without host sleep.")


def collect_findings(ready, found, full=False):
    window = "" if full else "&sinceSeconds=90"
    for name, pod in ready.items():
        if pod["metadata"]["labels"]["app"] != "auto-agent":
            continue
        logs = api(f"{AGENT}/{name}/log?container=agent&timestamps=true{window}", raw=True)
        for stamp, key in re.findall(r"(?m)^(\S+) .*CrashLoopBackOff detected on scale-test/(load-\d+) ", logs):
            detected = log_time(stamp)
            found[key] = min(found.get(key, detected), detected)


def measure():
    leader = api(LEASE)["spec"]["holderIdentity"]
    ready = agents()
    nodes = [n for n, p in ready.items() if p["metadata"]["labels"]["app"] == "auto-agent"]
    if len(nodes) != 2 or leader not in ready:
        raise RuntimeError("missing leader or node watcher")
    print("leader", leader, "watchers", nodes)
    peak = {}
    found = {}
    sent = {}
    restart = {}
    before = api_counts()
    wall_start = time.time()
    start = time.monotonic()
    for tick in range(18000):
        time.sleep(max(0, start + tick / 10 - time.monotonic()))
        # A fresh persistent crash every 30 seconds. Keep updating its status.
        i = tick // 300 if tick % 300 == 0 else tick % 1000
        name = f"load-{i}"
        if tick % 300 == 0:
            sent[name] = time.time()
        state = {"phase": "Running", "message": f"tick-{tick}"}
        if name in sent:
            state["containerStatuses"] = [dict(name="app", image="registry.k8s.io/pause:3.10",
                imageID="", ready=False, restartCount=6, state=dict(waiting=dict(reason="CrashLoopBackOff")))]
        api(f"{PODS}/{name}/status", "PATCH", {"status": state})
        if tick in (6050, 12050):
            victim = leader if tick == 6050 else nodes[0]
            restart[victim] = time.monotonic()
            api(AGENT + "/" + victim, "DELETE", {"gracePeriodSeconds": 5})
        if tick % 100:
            continue
        check_clock(time.monotonic() - start, time.time() - wall_start)
        ready = agents()
        active = api(LEASE)["spec"].get("holderIdentity")
        for victim, then in list(restart.items()):
            elapsed = time.monotonic() - then
            if elapsed > 120:
                raise RuntimeError("recovery exceeded 120s")
            if active in ready and active != victim and victim not in ready and len(ready) == 4:
                print("recovered", victim, elapsed)
                del restart[victim]
        collect_findings(ready, found)
        if tick % 600 == 0 and not restart:
            for host in hosts:
                stats = api(f"/api/v1/nodes/{host}/proxy/stats/summary")
                for pod in stats["pods"]:
                    if pod["podRef"]["namespace"] == "auto-agent":
                        for c in pod["containers"]:
                            if c["name"] == "agent":
                                key = pod["podRef"]["name"]
                                peak[key] = max(peak.get(key, 0), c["memory"]["workingSetBytes"])
            for n, pod in ready.items():
                if pod["metadata"]["labels"]["app"] == "auto-agent":
                    watcher_metrics(n)
            print("updates", tick+1, "findings", len(found), "peak bytes", peak)
    elapsed = time.monotonic() - start
    check_clock(elapsed, time.time() - wall_start)
    if sent.keys() - found.keys():
        print("rechecking available watcher logs for", sorted(sent.keys() - found.keys()))
        collect_findings(agents(), found, full=True)
    after = api_counts()
    print("cluster requests/s", (after[0]-before[0])/elapsed, "HTTP 429", after[1]-before[1])
    final = {p["metadata"]["name"]: (p["metadata"]["uid"], p["spec"]) for p in api(PODS)["items"]}
    if final != original or restart or sent.keys() != found.keys() or not peak:
        raise RuntimeError(f"workload changed={final != original}, recovering={sorted(restart)}, "
                           f"memory sampled={bool(peak)}, missing={sorted(sent.keys()-found.keys())}, "
                           f"unexpected={sorted(found.keys()-sent.keys())}")
    delays = sorted(found[k] - v for k, v in sent.items())
    p95 = delays[math.ceil(len(delays)*0.95)-1]
    print("seconds", elapsed, "updates/s", 18000/elapsed, "detection p95", p95, "findings", len(delays))
    if p95 >= 5 or elapsed > 1810 or any(v >= (512 if "controller" in k else 384)*2**20 for k,v in peak.items()):
        raise RuntimeError("scale target exceeded")


if __name__ == "__main__":
    if sys.argv[1:] == ["patch"]:
        patch()
        sys.exit()
    hosts = sorted(p["metadata"]["name"] for p in api("/api/v1/nodes")["items"])
    if hosts != [CLUSTER + "-control-plane", CLUSTER + "-worker"]:
        raise SystemExit("requires the dedicated agent-scale cluster")
    api("/api/v1/namespaces", "POST", dict(apiVersion="v1", kind="Namespace", metadata=dict(name="scale-test")))
    for host in hosts:
        api("/api/v1/nodes", "POST", dict(apiVersion="v1", kind="Node", metadata=dict(name="load-"+host),
                                         spec=dict(unschedulable=True)))
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        original = dict(pool.map(create, range(1000)))
    time.sleep(15)
    measure()
    print("PASS scale validation")
