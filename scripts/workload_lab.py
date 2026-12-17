"""TEST-12 local mixed workload. Requires the runner's dedicated kind context."""
from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
import json
import math
import os
import re
import time
from urllib.error import HTTPError

import scale
from e2e_parallel import NS, budget, get, k, proxy, ready, require, run

LAB = "mixed-test"
POLICIES = f"/apis/autoagent.io/v1alpha1/namespaces/{LAB}/autoremediationpolicies"
POLICY = POLICIES + "/trial"
IMAGE = "busybox:1.36"
DURATION = 180


def p95(before, after):
    require(before.keys() == after.keys() and math.inf in after, "missing histogram")
    delta = {le: after[le] - before[le] for le in sorted(after)}
    counts = list(delta.values())
    require(counts[-1] > 0 and counts[0] >= 0 and sorted(counts) == counts, "empty or reset histogram")
    return counts[-1], next(le for le, count in delta.items() if count >= math.ceil(counts[-1]*0.95))


def increment(policy):
    for retries in range(6):
        body = deepcopy(policy)
        annotations = body["metadata"]["annotations"]
        annotations["count"] = str(int(annotations["count"]) + 1)
        try:
            scale.api(POLICY, "PUT", body)
            return retries
        except HTTPError as error:
            if error.code != 409:
                raise
            policy = scale.api(POLICY)
    raise RuntimeError("policy conflict retry limit exceeded")


def queue(name):
    values = scale.watcher_metrics(name)
    for metric in ("overflow", "retries"):
        require(f"auto_agent_watcher_{metric}_total 0" in values, f"missing or nonzero {metric}")
    return {float(le): int(float(n)) for line in values for le, n in
            re.findall(r'auto_agent_watcher_queue_seconds_bucket\{le="([^"]+)"\} (\S+)', line)}


def memory(node, peak):
    stats = scale.api(f"/api/v1/nodes/{node}/proxy/stats/summary")
    for pod in stats["pods"]:
        if pod["podRef"]["namespace"] == NS:
            name = pod["podRef"]["name"]
            for c in pod["containers"]:
                if c["name"] == "agent":
                    peak[name] = max(peak.get(name, 0), c["memory"]["workingSetBytes"])


def workloads():
    for kind, name, replicas in (("Deployment", "api", 3), ("StatefulSet", "store", 2)):
        labels = {"app": name}
        template = dict(metadata=dict(labels=labels), spec=dict(containers=[
            dict(name="app", image=IMAGE, command=["sleep", "3600"])]))
        spec = dict(replicas=replicas, selector=dict(matchLabels=labels), template=template)
        if kind == "StatefulSet":
            spec["serviceName"] = name
            k("-n", LAB, "create", "service", "clusterip", name, "--clusterip=None", "--tcp=80:80")
        obj = dict(apiVersion="apps/v1", kind=kind, metadata=dict(name=name), spec=spec)
        k("-n", LAB, "create", "-f", "-", data=json.dumps(obj))
    for target in ("deployment/api", "statefulset/store"):
        run("kubectl", "-n", LAB, "rollout", "status", target, "--timeout=180s")


def check_probe(pod, uid, spec, node):
    # Admission returns an unbound spec. Only the scheduler's binding to
    # this lab's sole node may differ from the creation response.
    require(pod["metadata"]["uid"] == uid, "probe UID changed")
    require(spec.get("nodeName", node) == node, "unexpected initial node")
    expected = dict(spec, nodeName=node)
    changed = sorted(key for key in expected.keys() | pod["spec"].keys()
                     if key not in expected or key not in pod["spec"] or expected[key] != pod["spec"][key])
    require(not changed, f"probe spec fields changed: {changed}")


def measure():
    pods = scale.agents()
    watcher, = [name for name, pod in pods.items() if pod["metadata"]["labels"]["app"] == "auto-agent"]
    node = pods[watcher]["spec"]["nodeName"]
    peak = {}
    memory(node, peak)
    idle = scale.api_counts()
    then = time.monotonic()
    time.sleep(5)
    before = scale.api_counts()
    print("Idle requests/s", (before[0]-idle[0])/(time.monotonic()-then), "working set bytes", peak)
    start_hist = queue(watcher)
    scale.api(POLICIES, "POST", dict(apiVersion="autoagent.io/v1alpha1", kind="AutoRemediationPolicy",
              metadata=dict(name="trial", annotations={"count": "0"}),
              spec=dict(targetSelector=dict(matchLabels=dict(app="api")), actions=dict(restartStuckPods=False))))
    workloads()
    k("-n", LAB, "create", "job", "batch", "--image="+IMAGE, "--", "sleep", "10")
    faults = {}
    for name in ("probe-a", "probe-b", "probe-c"):
        # Fail twice, then recover on the next kubelet restart with the same UID.
        command = "if [ -e /state/two ]; then exec sleep 3600; fi; " \
                  "if [ -e /state/one ]; then touch /state/two; else touch /state/one; fi; exit 1"
        container = dict(name="probe", image=IMAGE, command=["sh", "-c", command],
                         volumeMounts=[dict(name="state", mountPath="/state")])
        spec = dict(containers=[container], volumes=[dict(name="state", emptyDir={})])
        body = dict(apiVersion="v1", kind="Pod", metadata=dict(name=name), spec=spec)
        pod = scale.api(f"/api/v1/namespaces/{LAB}/pods", "POST", body)
        faults[name] = (pod["metadata"]["uid"], pod["spec"], scale.log_time(pod["metadata"]["creationTimestamp"]))
        print("Injected", name, faults[name][0], pod["metadata"]["creationTimestamp"])
    for name, (uid, spec, _) in faults.items():
        run("kubectl", "-n", LAB, "wait", "--for=condition=PodScheduled", "pod/"+name, "--timeout=60s")
        check_probe(get("pod", name, LAB), uid, spec, node)
    start = time.monotonic()
    conflicts = writes = 0
    with ThreadPoolExecutor(3) as pool:
        reservation = pool.submit(budget)
        while time.monotonic() - start < DURATION:
            # Two writers deliberately race from the same resourceVersion.
            current = scale.api(POLICY)
            conflicts += sum(pool.map(increment, [current, current]))
            writes += 2
            k("-n", LAB, "annotate", "pods", "-l", "app=api", f"sample={writes}", "--overwrite")
            if writes == 6:
                k("-n", LAB, "rollout", "restart", "deployment/api")
            memory(node, peak)
            print("Elapsed", round(time.monotonic()-start), "seconds, policy writes", writes, "retries", conflicts)
            time.sleep(10)
        require(reservation.result() == get("cm", "auto-agent-budgets")["data"]["reservations.json"],
                "reservation changed")
    final = scale.api(POLICY)["metadata"]
    print("Policy version", final["resourceVersion"], "writes", writes, "conflicts retried", conflicts)
    require(writes >= 6 and conflicts >= writes//2 and int(final["annotations"]["count"]) == writes,
            "missing contention or lost writes")
    run("kubectl", "-n", LAB, "rollout", "status", "deployment/api", "--timeout=90s")
    run("kubectl", "-n", LAB, "wait", "--for=condition=complete", "job/batch", "--timeout=60s")
    require(set(scale.agents()) == set(pods), "agent set changed")
    logs = k("-n", NS, "logs", watcher, "-c", "agent", "--timestamps")
    for name, (uid, spec, created) in faults.items():
        pod = get("pod", name, LAB)
        check_probe(pod, uid, spec, node)
        status, = pod["status"]["containerStatuses"]
        require(status["ready"] and status["restartCount"] >= 2, "probe did not recover: "+name)
        stamps = re.findall(r"(?m)^(\S+) .*CrashLoopBackOff detected on mixed-test/" + name + " ", logs)
        require(any(scale.log_time(t) >= created for t in stamps), "missing finding for "+name)
        print("Detected", name, uid, stamps[0])
    samples, bound = p95(start_hist, queue(watcher))
    after = scale.api_counts()
    print("Queue samples", samples, "p95 upper bound seconds", bound, "HTTP 429", after[1]-before[1],
          "peak bytes", peak)
    require(bound <= 1 and after[1] == before[1], "queue or throttling limit exceeded")
    require(all(0 < peak.get(n, 0) < (512 if "controller" in n else 384)*2**20 for n in pods),
            "memory missing or above limit")
    print("PASS mixed workload")


def main():
    cluster = os.environ["CLUSTER"]
    require(re.fullmatch("agent-wiki-[0-9a-f]{10}-workload", cluster)
            and k("config", "current-context") == "kind-"+cluster, "wrong context")
    uid = k("get", "namespace", LAB, "-o", "jsonpath={.metadata.uid}")
    require(uid and uid == os.environ["MIXED_UID"], "wrong namespace")
    ready(os.environ["TAG"])
    require(get("cm", "auto-agent-config")["data"]["FIX_NAMESPACES"] == "", "nonempty repair scope")
    run("go", "test", "-tags", "kindbudget", "-run", "^$", "./internal/kube")
    with proxy() as port:
        scale.PORT = int(port)
        measure()


if __name__ == "__main__":
    main()
