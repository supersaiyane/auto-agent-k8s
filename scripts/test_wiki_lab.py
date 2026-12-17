"""Negative controls for DOC-06, without Docker."""
import unittest
import wiki_lab as lab


class Evidence(unittest.TestCase):
    def setUp(self):
        self.incident = dict(type="incident", namespace="test1", pod="preview-crash", reason="CrashLoopBackOff")
        self.audit = dict(self.incident, type="audit", action="delete_pod", result="simulated",
                          message="WOULD deleted pod")
        self.before = dict(metadata=dict(uid="old"), spec=dict(nodeName="node"))

    def test_complete(self):
        self.assertTrue(lab.evidence([self.incident, self.audit]))
        lab.unchanged(self.before, self.before)

    def test_missing_or_unrelated(self):
        for events in ([], [self.incident], [self.audit], [self.incident, dict(self.audit, pod="other")],
                       [self.incident, dict(self.audit, namespace="other")]):
            self.assertFalse(lab.evidence(events))

    def test_bad_decisions(self):
        for extra in (dict(result="success"), dict(result="blocked"), dict(message="blocked by policy")):
            with self.assertRaises(RuntimeError):
                lab.evidence([self.incident, self.audit, dict(self.audit, **extra)])

    def test_replacement_or_change(self):
        for change in (dict(metadata=dict(uid="new")), dict(spec=dict(nodeName="elsewhere"))):
            with self.assertRaises(RuntimeError):
                lab.unchanged(self.before, dict(self.before, **change))


if __name__ == "__main__":
    unittest.main(verbosity=2)
