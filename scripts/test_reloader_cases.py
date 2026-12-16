"""Offline checks for the reloader evidence and disposable cluster runner."""
import base64
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from reloader_cases import check_recovery, check_markers, check_order, fixture, ready, Trial


class Evidence(unittest.TestCase):
    def test_order(self):
        self.assertFalse(check_order("ab", {"a": 1, "b": 0}, {"a": False, "b": True}))
        self.assertTrue(check_order("ab", {"a": 1, "b": 1}, {"a": True, "b": True}))
        for counts in ({"a": 2, "b": 0}, {"a": 0, "b": 1}, {"a": 1, "b": 1}):
            with self.assertRaises(RuntimeError):
                check_order("ab", counts, {"a": False, "b": True})

    def test_old_available(self):
        item = {"metadata": {"generation": 2}, "spec": {"replicas": 1},
                "status": {"replicas": 2, "observedGeneration": 2,
                           "availableReplicas": 1, "updatedReplicas": 1}}
        self.assertFalse(ready(item))
        item["status"]["replicas"] = 1
        self.assertTrue(ready(item))
        item["status"]["observedGeneration"] = 1
        self.assertFalse(ready(item))

    def test_mixed_input_and_failure(self):
        def container(name):
            return fixture(name, "test", both=True)["spec"]["template"]["spec"]["containers"][0]
        self.assertEqual([v["name"] for v in container("mixed")["env"]], ["LEVEL", "TOKEN"])
        for letter in "abc":
            command = container("rel-05-" + letter)["readinessProbe"]["exec"]["command"][-1]
            result = subprocess.run(["sh", "-c", command], env={"LEVEL": "stalled", "TOKEN": "ok"})
            self.assertEqual(result.returncode, int(letter == "b"))

    def test_unrelated_consumer(self):
        trial = Trial("kind-test", "REL-03")
        trial.targets = ["api"]
        trial.changed = lambda: ({"api": 1, "unrelated": 1}, {"api": True})
        with self.assertRaisesRegex(RuntimeError, "unrelated"):
            trial.wave()

    def test_secret_markers(self):
        check_markers("secret/rel-10 key level")
        for text in ("demo-initial", "demo-stalled", "demo-recovered"):
            for value in (text, base64.b64encode(text.encode()).decode()):
                with self.assertRaises(RuntimeError):
                    check_markers("prefix " + value + " suffix")

    def test_recovery_rejects_old_or_rolled_back_template(self):
        item = fixture("rel-10-api", "rel-10", secret=True)
        metadata = item["spec"]["template"]["metadata"]
        for annotations in ({}, {"auto-agent.io/reload-c6fdd1577f": "old"}):
            metadata["annotations"] = annotations
            with self.assertRaisesRegex(RuntimeError, "corrected reload"):
                check_recovery(item, "secret/rel-10", "demo-recovered")
        metadata["annotations"] = {"auto-agent.io/reload-c6fdd1577f": "22095897db614921"}
        check_recovery(item, "secret/rel-10", "demo-recovered")

    def test_evidence(self):
        trial = Trial("kind-test", "REL-10")
        record = {"object": "secret/rel-10", "workloads": [
            {"workload": "deployment/rel-10-api", "result": r} for r in ("failed", "healthy")]}
        events = [{"reason": "ConfigReloadFailed", "workload": "deployment/rel-10-api"}]
        def respond(*args, **kwargs):
            if args[0] == "exec":
                return json.dumps([record]) + "\n\n" + json.dumps(events) + "\n\n"
            return "rel-10-api ConfigReloadFailed"
        trial.k = respond
        trial.check_surfaces()
        events[0]["message"] = "demo-recovered"
        with self.assertRaisesRegex(RuntimeError, "secret value"):
            trial.check_surfaces()
        del events[0]["message"]
        record["workloads"].pop()
        with self.assertRaisesRegex(RuntimeError, "missing reload"):
            trial.check_surfaces()

    def test_incomplete_evidence(self):
        trial = Trial("kind-test", "REL-05")
        for raw in ("[]\n\n", "[]\ninvalid", "[]\n[]\n[]", "{}\n[]", "[]\nnull"):
            trial.k = lambda *args: raw
            with self.assertRaises(RuntimeError):
                trial.evidence()

    def test_handover(self):
        from unittest.mock import Mock, patch
        trial = Trial("kind-test", "REL-06")
        pair = {"original": "uid-a", "standby": "uid-b"}
        trial.start = {"api": {"metadata": {"generation": 1}}}
        trial.get = Mock(return_value={"metadata": {"generation": 2},
                         "status": {"observedGeneration": 2, "updatedReplicas": 1},
                         "spec": {"replicas": 1}})
        trial.k = Mock()
        trial.controllers = Mock(side_effect=[pair, {"standby": "uid-b"}])
        trial.leader = Mock(side_effect=["original", "standby"])
        trial.changed = Mock(return_value=({"api": 1}, {"api": False}))
        with patch("reloader_cases.check_recovery") as verify:
            self.assertEqual(trial.handover("original", pair, "api"), "standby")
            verify.assert_called_once()
        self.assertIn("--current-replicas=2", trial.k.call_args.args)
        trial.k.reset_mock()
        trial.controllers = Mock(return_value={"original": "uid-a", "standby": "new"})
        with self.assertRaisesRegex(RuntimeError, "original two"):
            trial.handover("original", pair, "api")
        trial.k.assert_not_called()

    def test_runner(self):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp, "trace")
            for command in ("kind", "helm", "docker", "kubectl", "python3"):
                stub = Path(tmp, command)
                stub.write_text("""#!/bin/sh
echo "${0##*/} $*" >> "$TRACE"
case "${0##*/} $1 $2" in
  'kind create cluster') echo certificate-authority-data: test > "$KUBECONFIG";;
  'kind get kubeconfig') echo certificate-authority-data: test;;
  python3*) [ "$4" != "$FAIL_CASE" ] || exit 9;;
esac
""")
                stub.chmod(0o755)
            for case, fail in [("typo", ""), ("REL-04", ""), ("REL-07", ""), ("all", ""), ("all", "REL-01"),
                               ("remaining", ""), ("remaining", "REL-10")]:
                log.write_text("")
                result = subprocess.run(["sh", "scripts/e2e-reloader.sh"], capture_output=True,
                                        env=dict(os.environ, PATH=tmp + ":" + os.environ["PATH"],
                                                 TRACE=str(log), CASE=case, FAIL_CASE=fail,
                                                 KEEP="0", CLUSTER="runner-test"))
                lines = log.read_text().splitlines()
                if case == "typo":
                    self.assertEqual(lines, [])
                    self.assertNotEqual(result.returncode, 0)
                    continue
                self.assertEqual(result.returncode, 9 if fail else 0, result.stderr)
                self.assertEqual(lines[-1], "kind delete cluster --name runner-test")
                ran = [s.split()[-1] for s in lines if s.startswith("python3 ")]
                expected = ["REL-04", "REL-01"] if fail else (
                    [f"REL-{n:02d}" for n in range(1, 11)] if case == "all" else [case])
                if case == "remaining":
                    expected = ["REL-10", "REL-05", "REL-06"]
                    self.assertEqual(ran, expected)
                    self.assertNotIn(b"PASS REL-10", result.stdout if fail else b"")
                self.assertIn("loops.jobInterval=1h", log.read_text())
                self.assertCountEqual(ran, expected)
                self.assertEqual("reload.secrets=false" in log.read_text(), "REL-04" in expected)


if __name__ == "__main__":
    unittest.main()
