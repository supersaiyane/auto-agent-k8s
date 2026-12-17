"""DOC-06. Verify the dashboard and pod state in a runner-owned lab."""
import base64
import json
import os
import re
import subprocess
import time
import urllib.request

from e2e_parallel import NS, get, k, ready, require, run


def evidence(events):
    incident = simulated = False
    for event in events:
        if event.get("namespace") != "test1" or event.get("pod") != "preview-crash":
            continue
        if event.get("type") == "incident" and event.get("reason") == "CrashLoopBackOff":
            incident = True
        if event.get("type") == "audit" and event.get("action") == "delete_pod":
            require(event.get("result") == "simulated" and "blocked" not in event.get("message", "").lower(),
                    "unexpected deletion decision")
            if event.get("reason") == "CrashLoopBackOff" and "WOULD" in event.get("message", ""):
                simulated = True
    return incident and simulated


def unchanged(before, after):
    require(before["metadata"]["uid"] == after["metadata"]["uid"] and before["spec"] == after["spec"],
            "pod replaced or modified")


def check_dashboard(port):
    token = base64.b64decode(get("secret", "auto-agent-secrets")["data"]["DASHBOARD_TOKEN"]).decode()
    require(token, "empty dashboard token")
    url = "http://127.0.0.1:" + port + "/api/events?limit=500"
    request = urllib.request.Request(url, headers={"Authorization": "Bearer " + token})
    deadline = time.monotonic() + 240
    while time.monotonic() < deadline:
        with urllib.request.urlopen(request, timeout=10) as response:
            if evidence(json.load(response)):
                print("Dashboard confirmed CrashLoopBackOff and simulated delete_pod")
                return
        time.sleep(3)
    raise RuntimeError("no matching incident and simulated deletion within 240 seconds")


def main():
    name = os.environ["CLUSTER"]
    require(name.startswith("agent-wiki-") and k("config", "current-context") == "kind-" + name,
            "unexpected cluster")
    uid = k("get", "namespace", "wiki-fixture", "-o", "jsonpath={.metadata.uid}")
    require(uid and uid == os.environ["WIKI_UID"], "wrong fixture")
    ready(os.environ["TAG"])
    print("Both roles ready in dry-run")
    run("kubectl", "-n", "test1", "run", "preview-crash", "--image=busybox:1.36",
        "--restart=Always", "--", "sh", "-c", "exit 1")
    before = get("pod", "preview-crash", "test1")
    with subprocess.Popen(["kubectl", "-n", NS, "port-forward", "svc/auto-agent",
                           "--address=127.0.0.1", ":8080"], stdout=subprocess.PIPE, text=True) as proc:
        try:
            port = re.search(r"127[.]0[.]0[.]1:(\d+)", proc.stdout.readline())
            require(port, "dashboard forwarding failed")
            check_dashboard(port[1])
        finally:
            proc.terminate()
    unchanged(before, get("pod", "preview-crash", "test1"))
    print("Same pod UID and spec")
    run("kubectl", "-n", "test1", "delete", "pod", "preview-crash", "--wait", "--timeout=60s")


if __name__ == "__main__":
    main()
