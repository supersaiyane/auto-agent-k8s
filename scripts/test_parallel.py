"""Exercise orchestration without contacting Docker or Kubernetes."""
import contextlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock

import e2e_parallel as runner


class ParallelTest(unittest.TestCase):
    def test_concurrent_and_independent(self):
        barrier = threading.Barrier(3, timeout=5)
        token = "abc1234567"

        def fake(args, env, stdout, stderr):
            suite = args[-1]
            self.assertEqual(env["CLUSTER"], runner.SUITES[suite] + "-" + token)
            self.assertEqual(env["HELM_KUBECONTEXT"], "kind-" + env["CLUSTER"])
            self.assertEqual(env["KEEP"], "0")
            barrier.wait()
            if suite != "12":
                print("PASS TEST-" + suite, file=stdout)
            return subprocess.CompletedProcess(args, 1 if suite == "13" else 0)

        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(subprocess, "run", fake):
            root = Path(tmp)
            with contextlib.redirect_stdout(io.StringIO()):
                result = runner.schedule(root, token, list(runner.SUITES))
            self.assertEqual(result, 1)
            rows = (root / "summary.txt").read_text().splitlines()[1:]
            self.assertEqual([line.split()[1] for line in rows], ["PASS", "FAIL", "FAIL"])
            self.assertEqual(len(list(root.glob("TEST-*.log"))), 3)

    def test_success(self):
        with tempfile.TemporaryDirectory() as tmp, mock.patch.object(runner, "launch", return_value=("PASS", 1)):
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(runner.schedule(Path(tmp), "abc1234567", ["12"]), 0)
            self.assertIn("TEST-12  PASS", (Path(tmp) / "summary.txt").read_text())

    def test_context_and_uid_guards(self):
        name = "agent-upgrade-abc1234567"
        with mock.patch.dict(os.environ, CLUSTER=name, FIXTURE_UID="expected"), mock.patch.object(runner, "run") as run:
            for context, reason in [("other", "wrong context"), ("kind-" + name, "wrong fixture")]:
                with mock.patch.object(runner, "k", side_effect=[context, '{"metadata":{"uid":"other"}}']):
                    with self.assertRaisesRegex(RuntimeError, reason):
                        runner.worker("11")
            run.assert_not_called()

    def test_kube_timestamps(self):
        import scale
        self.assertAlmostEqual(scale.log_time("1970-01-01T00:00:01.123456789Z"), 1.123456)
        self.assertEqual(scale.log_time("1970-01-01T00:00:01Z"), 1)

    def test_soak_clock(self):
        import scale
        scale.check_clock(30, 30.05)
        for wall in (60, 10):
            with self.assertRaisesRegex(RuntimeError, "clock"):
                scale.check_clock(30, wall)

    def test_soak_log_reconciliation(self):
        import scale
        pods = {"watcher": {"metadata": {"labels": {"app": "auto-agent"}}}}
        found = {"load-1": 1}
        line = "1970-01-01T00:00:04.123456789Z I CrashLoopBackOff detected on scale-test/load-56 (pod)"
        with mock.patch.object(scale, "api", side_effect=["", line]) as api:
            scale.collect_findings(pods, found)
            self.assertNotIn("load-56", found)
            scale.collect_findings(pods, found, full=True)
            self.assertIn("sinceSeconds", api.call_args_list[0].args[0])
            self.assertNotIn("sinceSeconds", api.call_args_list[1].args[0])
            self.assertAlmostEqual(found["load-56"], 4.123456)
            self.assertEqual(found["load-1"], 1)
            self.assertNotIn("load-57", found)

    def test_invalid_scale_target(self):
        for key, value in [("SCALE_CLUSTER", "production"), ("SCALE_PROXY_PORT", "0")]:
            bad = subprocess.run([sys.executable, "-B", "scripts/scale.py", "patch"],
                                 env=dict(os.environ, **{key: value}), input="", text=True, capture_output=True)
            self.assertNotEqual(bad.returncode, 0)
            self.assertIn("invalid scale cluster", bad.stderr)

    def test_valid_scale_patch(self):
        ds = {"spec": {"template": {"spec": {"containers": [{"env": [{"name": "NODE_NAME"}]}]}}}}
        patch = runner.output(sys.executable, "scripts/scale.py", "patch", data=json.dumps(ds))
        self.assertEqual(json.loads(patch)[1]["value"][1]["value"], "load-$(SCALE_HOST)")

    def test_rollback_recovery(self):
        for retained in (True, False):
            with self.subTest(retained=retained), contextlib.ExitStack() as stack:
                folder = stack.enter_context(tempfile.TemporaryDirectory())
                stack.enter_context(mock.patch.dict(os.environ, RUN_DIR=folder, CLUSTER="test", TAG="local"))
                values = {}
                ledger = '{"policy":[1]}'

                def command(*args, **kwargs):
                    if "create" in args and "auto-agent-approvals" in args:
                        values["queue"] = json.loads(args[-1].split("queue.json=")[1])
                    if "--ignore-not-found" in args:
                        return "cm" if retained else ""
                    if "patch" in args:
                        self.assertFalse(retained)
                        values.update(json.loads(args[-1]))
                    return ""

                def execute(*args, **kwargs):
                    if args[0] == "git":
                        Path(folder, "baseline.tar").touch()
                    if args[:2] == ("helm", "rollback") and retained:
                        values["data"] = {"reservations.json": ledger}

                values["metadata"] = {"resourceVersion": "1"}
                for name in ("helm", "ready", "check_stale"):
                    stack.enter_context(mock.patch.object(runner, name))
                stack.enter_context(mock.patch.object(runner, "run", execute))
                stack.enter_context(mock.patch.object(runner, "k", command))
                stack.enter_context(mock.patch.object(runner, "budget", return_value=ledger))
                stack.enter_context(mock.patch.object(runner, "get", return_value=values))
                stack.enter_context(mock.patch.object(runner, "saved_state",
                    lambda: ({"fixNamespaces": ""}, values["queue"], ("private",))))
                with contextlib.redirect_stdout(io.StringIO()):
                    runner.upgrade()
                self.assertEqual(values["data"]["reservations.json"], ledger)


if __name__ == "__main__":
    unittest.main(verbosity=2)
