"""Dry-run validation on the private agent-scale kind cluster only."""
import concurrent.futures
import json
import math
import re
import sys
import time
import urllib.request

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
    req = urllib.request.Request("http://127.0.0.1:18085" + path, data,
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
    delays = []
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
        ready = agents()
        active = api(LEASE)["spec"].get("holderIdentity")
        for victim, then in list(restart.items()):
            elapsed = time.monotonic() - then
            if elapsed > 120:
                raise RuntimeError("recovery exceeded 120s")
            if active in ready and active != victim and victim not in ready and len(ready) == 4:
                print("recovered", victim, elapsed)
                del restart[victim]
        for n, pod in ready.items():
            if pod["metadata"]["labels"]["app"] == "auto-agent":
                logs = api(f"{AGENT}/{n}/log?container=agent&timestamps=true&sinceSeconds=90", raw=True)
                for stamp, key in re.findall(r"(?m)^(\S+) .*CrashLoopBackOff detected on scale-test/(load-\d+) ", logs):
                    from datetime import datetime
                    found.setdefault(key, datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp())
        if tick % 600 == 0 and not restart:
            for host in hosts:
                stats = api(f"/api/v1/nodes/{host}/proxy/stats/summary")
                for pod in stats["pods"]:
                    if pod["podRef"]["namespace"] == "auto-agent":
                        for c in pod["containers"]:
                            if c["name"] == "agent":
                                key = pod["podRef"]["name"]
                                peak[key] = max(peak.get(key, 0), c["memory"]["workingSetBytes"])
            for n in ready:
                metrics = api(f"{AGENT}/{n}:8080/proxy/metrics", raw=True)
                print(n, [x for x in metrics.splitlines() if x.startswith("auto_agent_watcher_")])
            print("updates", tick+1, "findings", len(found), "peak bytes", peak)
    elapsed = time.monotonic() - start
    final = {p["metadata"]["name"]: (p["metadata"]["uid"], p["spec"]) for p in api(PODS)["items"]}
    if final != original or restart or sent.keys() != found.keys() or not peak:
        raise RuntimeError(f"changed workload, incomplete recovery or metrics, missing {sent.keys()-found.keys()}")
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
    if hosts != ["agent-scale-control-plane", "agent-scale-worker"]:
        raise SystemExit("requires the dedicated agent-scale cluster")
    api("/api/v1/namespaces", "POST", dict(apiVersion="v1", kind="Namespace", metadata=dict(name="scale-test")))
    for host in hosts:
        api("/api/v1/nodes", "POST", dict(apiVersion="v1", kind="Node", metadata=dict(name="load-"+host),
                                         spec=dict(unschedulable=True)))
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        original = dict(pool.map(create, range(1000)))
    time.sleep(15)
    measure()
