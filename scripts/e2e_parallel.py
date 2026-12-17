"""Run local validation suites in separate kind clusters. Never publish images."""
import concurrent.futures
import contextlib
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

SUITES = {"11": "agent-upgrade", "12": "agent-scale", "13": "agent-platform"}
NS = "auto-agent"
CHART = "charts/auto-agent"
OLD = "v1.0.1"
NODES = """kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
- role: worker
"""


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def output(*args, data=None):
    return subprocess.check_output(args, input=data, text=True, timeout=90).strip()


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def k(*args, data=None):
    return output("kubectl", "--request-timeout=60s", *args, data=data)


def get(kind, name, ns=NS):
    return json.loads(k("-n", ns, "get", kind, name, "-o", "json"))


def helm(action, chart, tag):
    run("helm", action, NS, chart, "-n", NS, "--create-namespace",
        "--set", "image.repository=auto-agent", "--set", "image.tag=" + tag,
        "--set", "image.pullPolicy=Never", "--set", "agent.mode=dry-run",
        "--set", "dashboard.token=parallel-fixture", "--set", "slack.signingSecret=parallel-fixture",
        "--set", "approvals.groups={slack:UE2E}", "--wait", "--timeout", "5m")
    ready(tag)


def ready(tag):
    for target in ("deployment/auto-agent-controller", "daemonset/auto-agent"):
        run("kubectl", "-n", NS, "rollout", "status", target, "--timeout=180s")
    require(get("cm", "auto-agent-config")["data"]["AUTO_MODE"] == "dry-run", "unsafe mode")
    pods = json.loads(k("-n", NS, "get", "pods", "-o", "json"))["items"]
    roles = set()
    for pod in pods:
        if pod["metadata"].get("deletionTimestamp"):
            continue
        for c in pod["status"].get("containerStatuses", []):
            if c["name"] == "agent":
                image = next(x["image"] for x in pod["spec"]["containers"] if x["name"] == "agent")
                require(c["ready"] and image == "auto-agent:" + tag and c["imageID"], "wrong agent image or readiness")
                roles.add(pod["metadata"]["labels"]["app"])
                print("Ready", pod["metadata"]["name"], image, c["imageID"])
    require(roles == {"auto-agent", "auto-agent-controller"}, "missing agent role")


@contextlib.contextmanager
def proxy():
    with subprocess.Popen(["kubectl", "proxy", "--address=127.0.0.1", "--port=0"],
                          stdout=subprocess.PIPE, text=True) as proc:
        try:
            match = re.search(r"127[.]0[.]0[.]1:(\d+)", proc.stdout.readline())
            require(match, "no private proxy port")
            yield match[1]
        finally:
            proc.terminate()


def budget():
    env = dict(os.environ, E2E_BUDGET_CONFIG=os.environ["KUBECONFIG"], E2E_BUDGET_NS=NS)
    result = output_go(env)
    require("--- PASS: TestKindBudget " in result, "missing shared budget proof")
    ledger = get("cm", "auto-agent-budgets")["data"]["reservations.json"]
    require(len(json.loads(ledger).get(NS + "/e2e-budget", [])) == 1, "expected exactly one winning reservation")
    print("Policy race verified one winner, refused replay and persisted reservation")
    return ledger


def output_go(env):
    return subprocess.check_output(["go", "test", "-v", "-tags", "kindbudget", "-count=1",
                                    "-run", "^TestKindBudget$", "./internal/kube"],
                                   env=env, text=True, timeout=300)


def soak():
    run("kubectl", "label", "nodes", "--all", "scale-host=yes")
    helm("install", CHART, os.environ["TAG"])
    patch = output(sys.executable, "scripts/scale.py", "patch", data=k("-n", NS, "get", "ds", NS, "-o", "json"))
    k("-n", NS, "patch", "ds", NS, "--type=json", "-p", patch)
    run("kubectl", "-n", NS, "rollout", "status", "ds/auto-agent", "--timeout=180s")
    with proxy() as port, concurrent.futures.ThreadPoolExecutor(1) as pool:
        env = dict(os.environ, SCALE_CLUSTER=os.environ["CLUSTER"], SCALE_PROXY_PORT=port)
        # Warm the budget probe before starting the timed workload.
        run("go", "test", "-tags", "kindbudget", "-run", "^$", "./internal/kube")
        with subprocess.Popen([sys.executable, "-Bu", "scripts/scale.py"], env=env,
                              stdout=subprocess.PIPE, text=True) as proc:
            probe = None
            passed = False
            try:
                for line in proc.stdout:
                    print(line, end="")
                    if line.startswith("updates ") and probe is None:
                        probe = pool.submit(budget)
                    if line.strip() == "PASS scale validation":
                        passed = True
                require(proc.wait() == 0 and passed and probe is not None, "incomplete scale validation")
                require(probe.result() == get("cm", "auto-agent-budgets")["data"]["reservations.json"],
                        "ledger changed during soak")
            finally:
                if proc.poll() is None:
                    proc.terminate()


def platform_check():
    image = "auto-agent:" + os.environ["TAG"]
    platform = output("docker", "image", "inspect", image, "--format", "{{.Os}}/{{.Architecture}}")
    version = json.loads(k("version", "-o", "json"))["serverVersion"]["gitVersion"]
    nodes = json.loads(k("get", "nodes", "-o", "json"))["items"]
    require(len(nodes) == 1, "expected one clean node")
    node = nodes[0]["status"]["nodeInfo"]
    require(platform == node["operatingSystem"] + "/" + node["architecture"], "node and image differ")
    require(platform in ("linux/arm64", "linux/amd64"), "unexpected platform")
    print("Native matrix", version, platform, output("helm", "show", "chart", CHART).split("version: ")[-1], output("docker", "image", "inspect", image, "--format", "{{.Id}}"))
    helm("install", CHART, os.environ["TAG"])
    result = subprocess.check_output(["helm", "test", NS, "-n", NS, "--timeout", "180s"], text=True, timeout=210)
    require(re.search(r"Phase:\s+Succeeded", result), "helm test missing success")
    print("Clean install and Helm test passed", version, platform)
    for arch, machine in (("amd64", 62), ("arm64", 183)):
        binary = Path(os.environ["RUN_DIR"]) / ("agent-" + arch)
        try:
            run("go", "build", "-o", binary, "./cmd/auto-agent",
                env=dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0"))
            with binary.open("rb") as src:
                header = src.read(20)
            require(header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:20], "little") == machine,
                    "unexpected ELF platform")
            print("Cross-build confirmed linux/" + arch)
        finally:
            binary.unlink(missing_ok=True)


def saved_state():
    values = get("secret", "auto-agent-secrets")["data"]
    keys = ("INTERNAL_TOKEN", "DASHBOARD_TOKEN", "SLACK_SIGNING_SECRET")
    require(all(values.get(key) for key in keys), "empty credential")
    return (get("cm", "auto-agent-scope")["data"],
            json.loads(get("cm", "auto-agent-approvals")["data"]["queue.json"]),
            tuple(values[key] for key in keys))


def check_stale():
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        leader = get("lease", "auto-agent-leader")["spec"].get("holderIdentity")
        pods = json.loads(k("-n", NS, "get", "pods", "-o", "json"))["items"]
        if any(p["metadata"]["name"] == leader and not p["metadata"].get("deletionTimestamp")
               and any(s["ready"] for s in p["status"].get("containerStatuses", [])) for p in pods):
            break
        time.sleep(2)
    else:
        raise RuntimeError("no ready leader")
    with subprocess.Popen(["kubectl", "-n", NS, "port-forward", "pod/" + leader,
                           "--address=127.0.0.1", ":8080"], stdout=subprocess.PIPE, text=True) as proc:
        try:
            port = re.search(r"127[.]0[.]0[.]1:(\d+)", proc.stdout.readline())
            require(port, "no controller port")
            payload = dict(type="block_actions", user=dict(id="UE2E", username="fixture"),
                           actions=[dict(action_id="approve_fix", value="legacy")])
            body = urllib.parse.urlencode({"payload": json.dumps(payload)}).encode()
            ts = str(int(time.time()))
            signature = hmac.new(b"parallel-fixture", b"v0:" + ts.encode() + b":" + body, hashlib.sha256)
            req = urllib.request.Request("http://127.0.0.1:" + port[1] + "/api/slack/actions", body,
                                         {"X-Slack-Request-Timestamp": ts,
                                          "X-Slack-Signature": "v0=" + signature.hexdigest()})
            with urllib.request.urlopen(req, timeout=30) as response:
                require(b"approval target changed" in response.read(), "legacy approval was not refused as stale")
        finally:
            proc.terminate()
    records = {row["id"]: row for row in saved_state()[1]}
    require(records["legacy"].get("result") == "blocked" and records["pending"]["state"] == "pending",
            "unexpected queue transition")
    require(not k("-n", "default", "get", "jobs", "-o", "name"), "unexpected Job")


def upgrade():
    root = Path(os.environ["RUN_DIR"])
    tag = os.environ["TAG"]
    old_tag = tag + "-old"
    print("Baseline", OLD, output("git", "rev-parse", OLD + "^{commit}"))
    with tempfile.TemporaryDirectory() as src:
        archive = root / "baseline.tar"
        run("git", "archive", "--output=" + str(archive), OLD)
        run("tar", "-xf", archive, "-C", src)
        archive.unlink()
        run("docker", "build", "--build-arg", "VERSION=" + OLD, "-t", "auto-agent:" + old_tag, src)
        run("kind", "load", "docker-image", "auto-agent:" + old_tag, "--name", os.environ["CLUSTER"])
        helm("install", str(Path(src) / CHART), old_tag)
    now = datetime.now(timezone.utc).replace(microsecond=0)
    # The tagged release stored proposals without target UIDs. Never execute them.
    queue = [dict(id=name, summary="upgrade fixture", state="pending", created=now.isoformat(),
                  expires=(now + timedelta(hours=1)).isoformat(),
                  fix=dict(action="run_cronjob_now", namespace="default", name=name, job=name + "-manual"))
             for name in ("legacy", "pending")]
    k("-n", NS, "create", "configmap", "auto-agent-scope", "--from-literal=fixNamespaces=")
    k("-n", NS, "create", "configmap", "auto-agent-approvals", "--from-literal=queue.json=" + json.dumps(queue))
    expected = saved_state()
    require(expected[1] == queue and expected[0] == {"fixNamespaces": ""}, "missing initial state")
    helm("upgrade", CHART, tag)
    require(saved_state() == expected, "state changed on upgrade")
    ledger = budget()
    run("helm", "rollback", NS, "1", "-n", NS, "--wait", "--timeout", "5m")
    ready(old_tag)
    require(saved_state() == expected, "state changed on rollback")
    present = k("-n", NS, "get", "cm", "auto-agent-budgets", "--ignore-not-found", "-o", "name")
    if present:
        require(get("cm", "auto-agent-budgets")["data"]["reservations.json"] == ledger, "rollback lost entries")
    helm("upgrade", CHART, tag)
    require(saved_state() == expected, "state changed on return")
    live = get("cm", "auto-agent-budgets")
    if not present and not live.get("data"):
        # Only the isolated dry-run fixture may restore this known snapshot.
        patch = {"metadata": {"resourceVersion": live["metadata"]["resourceVersion"]},
                 "data": {"reservations.json": ledger}}
        k("-n", NS, "patch", "cm", "auto-agent-budgets", "--type=merge", "-p", json.dumps(patch))
        print("Ledger restored from private snapshot after rollback to pre-ledger release")
    else:
        print("Ledger retained automatically")
    require(get("cm", "auto-agent-budgets")["data"]["reservations.json"] == ledger, "ledger differs")
    check_stale()
    print("Verified scope, credentials, pending queue, ledger recovery and stale refusal")


def worker(suite):
    cluster = os.environ["CLUSTER"]
    require(re.fullmatch(SUITES[suite] + "-[a-f0-9]{10}", cluster), "unexpected cluster")
    require(k("config", "current-context") == "kind-" + cluster, "wrong context")
    uid = os.environ["FIXTURE_UID"]
    require(uid and json.loads(k("get", "namespace", "parallel-fixture", "-o", "json"))["metadata"]["uid"] == uid,
            "wrong fixture")
    run("kind", "load", "docker-image", "auto-agent:" + os.environ["TAG"], "--name", cluster)
    {"11": upgrade, "12": soak, "13": platform_check}[suite]()
    print("PASS TEST-" + suite)


def launch(root, token, suite):
    cluster = SUITES[suite] + "-" + token
    log = root / ("TEST-" + suite + ".log")
    env = dict(os.environ, RUN_DIR=str(root), TAG="parallel-" + token, CLUSTER=cluster, KEEP="0",
               HELM_KUBECONTEXT="kind-" + cluster)
    for key in ("KUBECTL", "HELM_KUBEAPISERVER", "HELM_KUBETOKEN", "KUBERNETES_MASTER"):
        env.pop(key, None)
    start = time.monotonic()
    with log.open("w") as dest:
        result = subprocess.run(["sh", "scripts/e2e-parallel-cluster.sh", suite], env=env,
                                stdout=dest, stderr=subprocess.STDOUT)
    lines = log.read_text(errors="replace").splitlines()
    ok = result.returncode == 0 and "PASS TEST-" + suite in lines
    if not ok:
        reasons = [line for line in lines if line.startswith("RuntimeError:")]
        print("TEST-" + suite, "failure log:", *reasons[:1], *lines[-10:], sep="\n")
    return ("PASS" if ok else "FAIL", round(time.monotonic() - start))


def monitor(root, token, stop):
    with (root / "resources.log").open("w") as log:
        while not stop.wait(30):
            try:
                names = output("docker", "ps", "--format", "{{.Names}}").splitlines()
                names = [n for n in names if any(n.startswith(prefix + "-" + token + "-") for prefix in SUITES.values())]
                if names:
                    print(datetime.now(timezone.utc).isoformat(), file=log, flush=True)
                    run("docker", "stats", "--no-stream", "--format", "{{.Name}} CPU={{.CPUPerc}} MEM={{.MemUsage}}",
                        *names, stdout=log, stderr=log, timeout=15)
            except (OSError, subprocess.SubprocessError) as error:
                print("sampling failed", type(error).__name__, file=log, flush=True)


def schedule(root, token, selected):
    results = {}
    stop = threading.Event()
    sampler = threading.Thread(target=monitor, args=(root, token, stop), daemon=True)
    sampler.start()
    try:
        with concurrent.futures.ThreadPoolExecutor(len(selected)) as pool:
            jobs = {pool.submit(launch, root, token, s): s for s in selected}
            for job in concurrent.futures.as_completed(jobs):
                suite = jobs[job]
                try:
                    results[suite] = job.result()
                except Exception as error:
                    print("TEST-" + suite, type(error).__name__, str(error))
                    results[suite] = ("FAIL", 0)
                print("TEST-" + suite, *results[suite], "seconds", flush=True)
    finally:
        stop.set()
        sampler.join(timeout=20)
    report = ["Suite    Result  Seconds  Log"]
    for s in selected:
        status, seconds = results[s]
        report.append(f"TEST-{s}  {status:6}  {seconds:7}  {root}/TEST-{s}.log")
    summary = "\n".join(report) + "\n"
    (root / "summary.txt").write_text(summary)
    print(summary)
    return int(any(value[0] != "PASS" for value in results.values()))


def main():
    selected = list(SUITES) if len(sys.argv) == 1 else sys.argv[1:]
    require(selected and all(s in SUITES for s in selected) and len(set(selected)) == len(selected),
            "use 11, 12 or 13 once per suite")
    token = secrets.token_hex(5)
    root = Path(tempfile.mkdtemp(prefix="auto-agent-parallel-", dir="/tmp"))
    print("Run directory", root, flush=True)
    (root / "nodes.yaml").write_text(NODES)
    for tool in ("docker", "kind", "kubectl", "helm", "go", "git"):
        require(shutil.which(tool), "missing " + tool)
    if subprocess.run(["docker", "info"], stdout=subprocess.DEVNULL).returncode:
        raise SystemExit("Docker unavailable. No clusters started.")
    tag = "auto-agent:parallel-" + token
    try:
        with tempfile.TemporaryDirectory() as src:
            for name in ("Dockerfile", "go.mod", "go.sum"):
                shutil.copy(name, src)
            for name in ("internal", "cmd"):
                shutil.copytree(name, Path(src) / name)
            run("docker", "build", "-t", tag, src)
        return schedule(root, token, selected)
    finally:
        for image in (tag, tag + "-old"):
            subprocess.run(["docker", "image", "rm", image], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--worker"]:
        worker(sys.argv[2])
    else:
        sys.exit(main())
