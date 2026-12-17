"""Live checks invoked by e2e-reloader.sh on a private kind cluster."""
import base64
import hashlib
import json
import os
import subprocess
import sys
import time

NS = "reload-test"
AGENT = "auto-agent"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def wait_for(check, message, timeout=120):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if check():
            return
        time.sleep(1)
    raise RuntimeError(message)


def check_order(names, counts, healthy):
    """A revision may advance once, after every predecessor is ready."""
    for i, name in enumerate(names):
        require(counts[name] in (0, 1), "unexpected revision count for " + name)
        if counts[name]:
            require(all(counts[n] and healthy[n] for n in names[:i]),
                    "overlapping or out-of-order rollout for " + name)
    return all(counts[n] and healthy[n] for n in names)


def fixture(name, obj, kind="Deployment", key="level", secret=False, both=False, delay=0):
    labels = {"app": name, "trial": obj}
    def variable(field, source):
        return {"name": field, "valueFrom": {source + "KeyRef": {"name": obj, "key": key}}}
    env = [] if secret else [variable("LEVEL", "configMap")]
    if secret or both:
        env.append(variable("TOKEN", "secret"))
    container = {"name": "demo", "image": "busybox:1.36", "env": env,
                 "command": ["sh", "-c", "sleep 3600"],
                 "readinessProbe": {"exec": {"command": ["sh", "-c",
                     'test "$TOKEN" != demo-stalled']},
                     "periodSeconds": 1}}
    if name == "rel-05-b":
        container["readinessProbe"]["exec"]["command"][-1] = 'test "$LEVEL" != stalled'
    spec = {"selector": {"matchLabels": labels}, "minReadySeconds": delay,
            "template": {"metadata": {"labels": labels},
                         "spec": {"terminationGracePeriodSeconds": 1, "containers": [container]}}}
    if kind == "Deployment":
        spec["progressDeadlineSeconds"] = max(30, delay + 30)
    if kind == "StatefulSet":
        spec["serviceName"] = name
    return {"apiVersion": "apps/v1", "kind": kind, "metadata": {"name": name, "labels": labels},
            "spec": spec}


def ready(item):
    s = item.get("status", {})
    target = s.get("desiredNumberScheduled", item["spec"].get("replicas", 1))
    updated = s.get("updatedNumberScheduled", s.get("updatedReplicas", 0))
    available = s.get("numberAvailable", s.get("availableReplicas", 0))
    return (target > 0 and s.get("observedGeneration", 0) >= item["metadata"]["generation"]
            and updated == available == s.get("replicas", target) == target
            and s.get("currentRevision") == s.get("updateRevision"))


def check_recovery(item, ref, value):
    # Match reloadAnnotation and usedHash for the fixture's single referenced key.
    key = "auto-agent.io/reload-" + hashlib.sha256(ref.encode()).hexdigest()[:10]
    digest = hashlib.sha256(b"level\0" + value.encode() + b"\0").hexdigest()[:16]
    annotations = item["spec"]["template"]["metadata"].get("annotations", {})
    require(annotations.get(key) == digest, "ready revision lacks corrected reload annotation")


def check_markers(text):
    for marker in ("demo-initial", "demo-stalled", "demo-recovered"):
        require(marker not in text and base64.b64encode(marker.encode()).decode() not in text,
                "secret value in reloader evidence")


class Trial:
    def __init__(self, context, scenario):
        self.context = context
        self.name = scenario.lower()
        self.scenario = scenario
        self.targets = []

    def k(self, *args, ns=NS, body=None):
        cmd = ["kubectl", "--context", self.context, "--request-timeout=20s", "-n", ns, *args]
        return subprocess.run(cmd, text=True, input=json.dumps(body) if body else None,
                              stdout=subprocess.PIPE, check=True, timeout=35).stdout

    def get(self, resource, ns=NS):
        return json.loads(self.k("get", resource, "-o", "json", ns=ns))

    def leader(self):
        return self.get("lease/auto-agent-leader", AGENT)["spec"].get("holderIdentity")

    def controllers(self):
        pods = json.loads(self.k("get", "pods", "-l", "app=auto-agent-controller",
                                 "-o", "json", ns=AGENT))["items"]
        return {p["metadata"]["name"]: p["metadata"]["uid"] for p in pods
                if not p["metadata"].get("deletionTimestamp")
                and any(c["type"] == "Ready" and c["status"] == "True"
                        for c in p["status"].get("conditions", []))}

    def handover(self, old, pair, first):
        require(len(pair) == 2 and old in pair and self.controllers() == pair,
                "expected the original two ready controllers")
        standby = next(n for n in pair if n != old)
        def active():
            item = self.get("deployment/" + first)
            generation = item["metadata"]["generation"]
            status = item["status"]
            if generation == self.start[first]["metadata"]["generation"]:
                return False
            check_recovery(item, "configmap/" + self.name, "updated")
            require(not ready(item), "first Deployment finished before handover")
            return (status.get("observedGeneration", 0) >= generation
                    and status.get("updatedReplicas", 0) == 1)
        wait_for(active, "no observed in-flight rollout")
        require(self.leader() == old, "leader changed before handover")
        # Scale down the disposable test controller pair so a newly created
        # pod cannot win the lease without having seen the ConfigMap edit.
        print("REL-06 handing over", old, "to", standby, flush=True)
        self.k("annotate", "pod", old, "controller.kubernetes.io/pod-deletion-cost=-100",
               "--overwrite", ns=AGENT)
        self.k("scale", "deployment/auto-agent-controller", "--current-replicas=2",
               "--replicas=1", ns=AGENT)
        wait_for(lambda: self.leader() == standby, "original standby did not acquire the lease", 60)
        require(self.controllers() == {standby: pair[standby]}, "standby identity changed")
        print("REL-06 lease acquired by", standby, "rollout state", self.changed(), flush=True)
        return standby

    def objects(self, resource):
        return json.loads(self.k("get", resource, "-l", "trial=" + self.name, "-o", "json"))["items"]

    def snapshot(self):
        items = self.objects("deployment,statefulset,daemonset")
        return {x["metadata"]["name"]: x for x in items}

    def add(self, suffix, **kwargs):
        name = self.name + suffix
        self.k("create", "-f", "-", body=fixture(name, self.name, **kwargs))
        self.targets.append(name)
        return name

    def change(self, value, secret=False, key="level"):
        resource = ("secret/" if secret else "configmap/") + self.name
        patch = {"stringData" if secret else "data": {key: value}}
        self.k("patch", resource, "--type=merge", "-p", json.dumps(patch))

    def changed(self):
        current = self.snapshot()
        require(set(current) == set(self.start), "workload disappeared")
        counts = {n: x["metadata"]["generation"] - self.start[n]["metadata"]["generation"]
                  for n, x in current.items()}
        for n in current:
            require(current[n]["metadata"]["uid"] == self.start[n]["metadata"]["uid"],
                    "workload replaced")
        return counts, {n: ready(x) for n, x in current.items()}

    def wave(self):
        counts, healthy = self.changed()
        require(all(counts[n] == 0 for n in counts if n not in self.targets),
                "unrelated consumer restarted")
        return check_order(self.targets, counts, healthy)

    def pod_ids(self):
        return sorted(p["metadata"]["uid"] for p in self.objects("pods"))

    def verify_env(self, name, field, expected):
        pods = [p for p in self.objects("pods") if p["metadata"]["labels"]["app"] == name
                and not p["metadata"].get("deletionTimestamp")]
        require(bool(pods), "missing consumer")
        for pod in pods:
            try:
                self.k("exec", pod["metadata"]["name"], "--", "sh", "-c",
                       'test "$' + field + '" = "$1"', "check", expected)
            except subprocess.CalledProcessError as exc:
                raise RuntimeError(f"{name} {field} verification failed (exec status {exc.returncode})") from None

    def run(self):
        case = self.scenario
        wait_for(self.leader, "no controller leader")
        if case in ("REL-05", "REL-10"):
            self.capture_alerts()
        self.k("create", "configmap", self.name, "--from-literal=level=initial", "--from-literal=other=stable")
        self.k("create", "secret", "generic", self.name, "--from-literal=level=demo-initial",
               "--from-literal=other=stable")
        if case == "REL-09":
            self.add("-ds", kind="DaemonSet")
            self.add("-sts", kind="StatefulSet")
        elif case in ("REL-01", "REL-05", "REL-06"):
            for suffix in ("-a", "-b", "-c"):
                self.add(suffix, delay=35 if case == "REL-06" and suffix == "-a" else 3)
        else:
            self.add("-api", secret=case in ("REL-03", "REL-10"), both=case in ("REL-04", "REL-08"))
            if case == "REL-03":
                self.add("-unrelated", key="other", secret=True)
        def initialized():
            items = self.snapshot()
            return set(items) == set(self.targets) and all(map(ready, items.values()))
        wait_for(initialized, "fixture readiness failed", 180)
        self.start = self.snapshot()
        first = self.targets[0]
        old_ids = self.pod_ids()
        if case in ("REL-02", "REL-04"):
            self.change("ignored", secret=case == "REL-04", key="other" if case == "REL-02" else "level")
            time.sleep(16)
            require(self.pod_ids() == old_ids and not any(self.changed()[0].values()),
                    "unexpected restart during negative check")
        if case == "REL-03":
            self.targets.pop()
        if case in ("REL-05", "REL-10"):
            self.stall(case == "REL-10")
            return
        old_leader = self.leader()
        if case == "REL-06":
            pair = self.controllers()
        if case in ("REL-03", "REL-08"):
            self.change("demo-rotated", secret=True)
        if case == "REL-07":
            start = time.monotonic()
            for i in range(20):
                self.change(str(i))
            require(time.monotonic() - start < 10, "burst exceeded debounce window")
        elif case != "REL-03":
            self.change("updated")
        if case == "REL-06":
            try:
                standby = self.handover(old_leader, pair, first)
                wait_for(self.wave, "reload did not finish", 180)
                require(self.leader() == standby, "lease changed during recovery")
            except Exception:
                print("REL-06 lease", self.leader(), "counts and readiness", self.changed(), flush=True)
                raise
            finally:
                self.k("scale", "deployment/auto-agent-controller", "--replicas=2", ns=AGENT)
        else:
            wait_for(self.wave, "reload did not finish", 180)
        time.sleep(12)
        require(self.wave(), "late duplicate or incomplete rollout")
        for name in self.targets:
            if case != "REL-03":
                self.verify_env(name, "LEVEL", "19" if case == "REL-07" else "updated")
            if case in ("REL-03", "REL-08"):
                self.verify_env(name, "TOKEN", "demo-rotated")
        print(case, "verified revisions", self.changed()[0])

    def stall(self, secret):
        name = self.targets[0 if secret else 1]
        self.change("demo-stalled" if secret else "stalled", secret=secret)
        def failed():
            item = self.get("deployment/" + name)
            return any(c.get("reason") == "ProgressDeadlineExceeded"
                       for c in item["status"].get("conditions", []))
        wait_for(failed, "stalled rollout not detected")
        ref = ("secret/" if secret else "configmap/") + self.name
        def recorded_failure():
            records, _ = self.evidence()
            return any(r["object"] == ref and r["done"] and any(
                w["workload"] == "deployment/" + name and w["result"] == "failed"
                for w in r["workloads"]) for r in records)
        wait_for(recorded_failure, "reloader did not record the stalled consumer", 45)
        time.sleep(12)
        counts, _ = self.changed()
        require(list(counts[n] for n in self.targets) == ([1] if secret else [1, 1, 0]),
                "unexpected progress after stall")
        self.start = self.snapshot()
        self.change("demo-recovered" if secret else "recovered", secret=secret)
        wait_for(self.wave, "corrected rollout did not recover", 180)
        expected = "demo-recovered" if secret else "recovered"
        recovered = self.snapshot()
        for target in self.targets:
            check_recovery(recovered[target], ref, expected)
            self.verify_env(target, "TOKEN" if secret else "LEVEL", expected)
        print(self.scenario, "verified recovery revisions", self.changed()[0])
        if secret:
            time.sleep(3)
            self.check_surfaces()

    def capture_alerts(self):
        if self.k("get", "pod/alert-sink", "--ignore-not-found", "-o", "name").strip():
            return
        # Disposable receiver. The agent sends synthetic notifications only inside kind.
        server = """
from http.server import BaseHTTPRequestHandler, HTTPServer
class Receiver(BaseHTTPRequestHandler):
    def do_POST(self):
        print(self.rfile.read(int(self.headers['Content-Length'])).decode(), flush=True)
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'ok')
HTTPServer(('', 8081), Receiver).serve_forever()
"""
        self.k("create", "-f", "-", body={
            "apiVersion": "v1", "kind": "Pod", "metadata": {"name": "alert-sink", "labels": {"sink": "local"}},
            "spec": {"automountServiceAccountToken": False, "containers": [{
                "name": "receiver", "image": "python:3.12-alpine", "command": ["python", "-c", server],
                "readinessProbe": {"tcpSocket": {"port": 8081}, "periodSeconds": 2}}]}})
        self.k("expose", "pod", "alert-sink", "--port=8081")
        wait_for(lambda: any(c["type"] == "Ready" and c["status"] == "True"
                             for c in self.get("pod/alert-sink")["status"].get("conditions", [])),
                 "alert receiver unavailable")

    def evidence(self):
        read = """
from urllib.request import Request, urlopen
for path in ('reloads', 'events?limit=500'):
    req = Request('http://auto-agent.auto-agent:8080/api/' + path,
                  headers={'Authorization': 'Bearer demo-reload'})
    print(urlopen(req, timeout=5).read().decode().strip())
"""
        raw = self.k("exec", "alert-sink", "--", "python", "-c", read)
        check_markers(raw)
        # Go's JSON encoder terminates each document with a newline.
        records = [line for line in raw.splitlines() if line.strip()]
        require(len(records) == 2, "expected both reloads and events responses")
        try:
            reloads, events = map(json.loads, records)
        except json.JSONDecodeError:
            raise RuntimeError("invalid JSON in dashboard evidence") from None
        require(isinstance(reloads, list) and isinstance(events, list),
                "expected arrays from reloads and events")
        return reloads, events

    def check_surfaces(self):
        reloads, events = self.evidence()
        outcomes = {w["result"] for r in reloads if r["object"] == "secret/" + self.name
                    for w in r["workloads"] if w["workload"] == "deployment/" + self.name + "-api"}
        require({"failed", "healthy"} <= outcomes, "missing reload failure or recovery evidence")
        require(any(e.get("reason") == "ConfigReloadFailed" and self.name in str(e) for e in events),
                "no failure in dashboard events")
        alerts = self.k("logs", "alert-sink")
        require(self.name in alerts, "missing synthetic notification")
        logs = self.k("logs", "-l", "app.kubernetes.io/component=controller",
                      "--all-containers", "--tail=-1", ns=AGENT)
        require(bool(logs.strip()), "no controller logs")
        check_markers(logs + alerts)


if __name__ == "__main__":
    context, scenario = sys.argv[1:]
    require(context.startswith("kind-") and os.environ.get("KUBECONFIG"), "private kind context required")
    trial = Trial(context, scenario)
    require(trial.get("namespace/" + NS)["metadata"]["uid"] == os.environ.get("TRIAL_UID"),
            "fixture namespace identity mismatch")
    trial.run()
