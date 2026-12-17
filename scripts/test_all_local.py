"""Exercise the local scheduler without Docker or access to a cluster."""
import os
from pathlib import Path
import sys
import threading
import tempfile
import unittest
from unittest.mock import patch

import all_local as runner


class LocalRun(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def test_exit_and_evidence(self):
        for code, message, expected in [(0, 'PASS', 0), (0, 'partial', 1), (1, 'PASS', 1)]:
            jobs = {'demo': ([sys.executable, '-c', f'print("{message}");exit({code})'], ['PASS'])}
            self.assertEqual(runner.schedule(self.root, jobs, 1), expected)

    def test_failure_continues_and_isolated(self):
        with patch.dict(os.environ, CASE='repair', KEEP='1', HELM_KUBEAPISERVER='bad', KUBE_CONTEXT='prod'):
            jobs = {'missing': (['/no/such/command'], []), 'next': ([sys.executable, '-c',
                'import os; e=os.environ; assert e["CASE"]=="all" and e["KEEP"]=="0";'
                'assert "HELM_KUBEAPISERVER" not in e and "KUBE_CONTEXT" not in e;'
                'print(e["CLUSTER"])'], ['agent-all-'])}
            self.assertEqual(runner.schedule(self.root, jobs, 1), 1)
            report = (self.root/'summary.txt').read_text()
            self.assertIn('missing FAIL', report)
            self.assertIn('next PASS', report)

    def test_limit_and_private_clusters(self):
        jobs = {name: ([sys.executable, '-c', 'import os;print(os.environ["CLUSTER"])'], [])
                for name in ('one', 'two', 'three')}
        self.assertEqual(runner.schedule(self.root, jobs, 2), 0)
        self.assertEqual(len({(self.root/(n+'.log')).read_text() for n in jobs}), len(jobs))
        for bad in ('0', '4', 'bad'):
            with self.assertRaises(ValueError):
                runner.workers(bad)

    def test_overlap(self):
        barrier = threading.Barrier(2, timeout=5)
        def task(root, name, job):
            barrier.wait()
            return "PASS", 1
        with patch.object(runner, "execute", task):
            self.assertEqual(runner.schedule(self.root, dict.fromkeys("abcd"), 2), 0)

    def test_docker_unavailable(self):
        with patch.object(runner.shutil, "which", return_value="tool"), \
             patch.object(runner.os, "access", return_value=True), \
             patch.object(runner.subprocess, "run") as command, \
             patch.object(runner, "schedule") as schedule:
            command.return_value.returncode = 1
            with self.assertRaisesRegex(SystemExit, "Docker unavailable"):
                runner.main()
            schedule.assert_not_called()

    def test_coverage(self):
        jobs = runner.JOBS
        for name in ('helm','raw','reloader','safety','review','recovery','rollback','delivery',
                     'pvc','wiki','local','ui','mutation','test11','test12','test13'):
            self.assertIn(name, jobs)
        self.assertEqual(next(iter(jobs)), 'test12')
        self.assertEqual(len(jobs['reloader'][1]), 10)
        self.assertEqual(len(jobs['safety'][1]), 7)


if __name__ == '__main__':
    unittest.main(verbosity=2)
