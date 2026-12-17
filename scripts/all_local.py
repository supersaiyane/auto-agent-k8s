"""Run the automated local suites with bounded concurrency and private logs."""
import concurrent.futures as futures
import fcntl
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time


def parallel(number):
    return ([sys.executable, "-Bu", "scripts/e2e_parallel.py", number], ["TEST-" + number + " PASS"])


JOBS = {
    "test12": parallel("12"),
    "reloader": (["sh", "scripts/e2e-reloader.sh"], [f"reloader: PASS REL-{n:02}" for n in range(1, 11)]),
    "helm": (["sh", "scripts/e2e-kind.sh"], ["e2e: PASS:", "e2e: PASS TEST-02:"]),
    "local": (["make", "-k", "test", "coverage-check", "test-safety", "test-reloader",
               "test-wiki-lab", "test-parallel", "test-all-local"], []),
    "ui": (["make", "-k", "ui-test", "test-approval-runner"], []),
    "mutation": (["sh", "scripts/mutation.sh"], ["mutation: PASS"]),
    "safety": (["sh", "scripts/e2e-safety.sh"], ["safety: PASS " + c for c in
               "dry-run policy scope repair rbac corrupt missing".split()]),
    "wiki": (["sh", "scripts/wiki_runner.sh"], ["PASS DOC-06 " + m for m in ("script", "manual", "helm")]),
    "raw": (["sh", "scripts/e2e-raw.sh"], ["e2e-raw: PASS:"]),
    "test11": parallel("11"),
    "test13": parallel("13"),
    "review": (["sh", "scripts/e2e-safety.sh"], ["safety: PASS review"]),
    **{case: (["sh", "scripts/e2e-recovery.sh", case], ["recovery: PASS"])
       for case in ("pvc", "delivery", "rollback", "recovery")},
}


def workers(value):
    count = int(value)
    if not 1 <= count <= 3:
        raise ValueError("LOCAL_JOBS must be 1, 2 or 3")
    return count


def execute(root, name, job):
    command, markers = job
    path = root / (name + ".log")
    start = time.monotonic()
    print(f"START {name} {path}", flush=True)
    with path.open("w") as log, tempfile.TemporaryDirectory(dir="/tmp") as tmp:
        env = dict(os.environ, CLUSTER="agent-all-" + secrets.token_hex(5) + "-" + name,
                   KEEP="0", CASE="review" if name == "review" else "all", MODE="dry-run",
                   TMPDIR=tmp, KUBECONFIG=str(Path(tmp) / "unused"), PYTHONDONTWRITEBYTECODE="1")
        for key in ("KUBECTL", "KUBE_CONTEXT", "KUBERNETES_MASTER", "CHART", "MAKEFLAGS",
                    "MFLAGS", "MAKEOVERRIDES", "HELM_KUBECONTEXT", "HELM_KUBEAPISERVER",
                    "HELM_KUBETOKEN", "HELM_NAMESPACE", "GIT_DIR", "GIT_WORK_TREE"):
            env.pop(key, None)
        cwd = None
        if name == "mutation":
            # Keep temporary mutations away from candidate builds and other test processes.
            cwd = Path(tmp) / "src"
            cwd.mkdir()
            for folder in ("cmd", "internal", "charts", "docs", "scripts", "deployment"):
                shutil.copytree(folder, cwd / folder)
            for file in ("go.mod", "go.sum", "Makefile"):
                shutil.copy(file, cwd / file)
            env["GREMLINS"] = str(Path("bin/tools/gremlins").resolve())
            env["MUTATION_WORKERS"] = "2"
        result = subprocess.run(command, env=env, cwd=cwd, stdout=log, stderr=subprocess.STDOUT)
    lines = path.read_text(errors="replace").splitlines()
    missing = [m for m in markers if not any(line.startswith(m) for line in lines)]
    if missing:
        with path.open("a") as log:
            print("Missing evidence:", *missing, file=log)
    return ("FAIL" if result.returncode or missing else "PASS", round(time.monotonic() - start))


def schedule(root, jobs, limit):
    summary = root / "summary.txt"
    start = time.monotonic()
    failures = []
    with summary.open("w") as report, futures.ThreadPoolExecutor(limit) as pool:
        pending = {pool.submit(execute, root, name, job): name for name, job in jobs.items()}
        try:
            while pending:
                done, _ = futures.wait(pending, timeout=30, return_when=futures.FIRST_COMPLETED)
                if not done:
                    running = [name for task, name in pending.items() if task.running()]
                    print(f"{round(time.monotonic() - start)} seconds. Running {' '.join(running)}", flush=True)
                for task in done:
                    name = pending.pop(task)
                    path = root / (name + ".log")
                    try:
                        status, seconds = task.result()
                    except Exception as error:
                        with path.open("a") as log:
                            print(type(error).__name__, error, file=log)
                        status, seconds = "FAIL", 0
                    if status != "PASS":
                        failures.append(name)
                    line = f"{name} {status} {seconds}s {path}"
                    print(line, file=report, flush=True)
                    print(f"[{len(jobs)-len(pending)}/{len(jobs)}] {line}", flush=True)
        finally:
            for task in pending:
                task.cancel()
    print("Failed suites:" if failures else "All suites passed", *failures)
    print("Summary", summary, "elapsed", round(time.monotonic() - start), "seconds")
    return int(bool(failures))


def main():
    limit = workers(os.environ.get("LOCAL_JOBS", "3"))
    for tool in ("docker", "kind", "kubectl", "helm", "go", "git", "node", "make"):
        if not shutil.which(tool):
            raise SystemExit("Missing " + tool)
    if not os.access("bin/tools/gremlins", os.X_OK):
        raise SystemExit("Missing gremlins. Run make tools first.")
    subprocess.run(["git", "rev-parse", "--verify", "v1.0.1^{commit}"], check=True)
    if subprocess.run(["docker", "info"], stdout=subprocess.DEVNULL).returncode:
        raise SystemExit("Docker unavailable. No clusters started.")
    # The Helm tests use fixed loopback ports. Do not run two batches here.
    with open(__file__, "rb") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("Another local batch is running in this checkout.")
        root = Path(tempfile.mkdtemp(prefix="auto-agent-all-", dir="/tmp"))
        print("Run directory", root, flush=True)
        return schedule(root, JOBS, limit)


if __name__ == "__main__":
    sys.exit(main())
