import unittest
from unittest.mock import patch
import workload_lab as lab


class Evidence(unittest.TestCase):
    def test_binding_only(self):
        original = {"containers": [{"name": "probe"}]}
        pod = {"metadata": {"uid": "one"}, "spec": dict(original, nodeName="lab")}
        lab.check_probe(pod, "one", original, "lab")
        self.assertNotIn("nodeName", original)
        for uid, spec in (("two", pod["spec"]), ("one", original), ("one", dict(original, nodeName="other")),
                          ("one", dict(pod["spec"], containers=[]))):
            with self.assertRaises(RuntimeError):
                lab.check_probe({"metadata": {"uid": uid}, "spec": spec}, "one", original, "lab")

    def test_incremental_rank(self):
        self.assertEqual(lab.p95({0.1: 3, 1: 5, float("inf"): 5},
                                 {0.1: 22, 1: 25, float("inf"): 25}), (20, 0.1))

    def test_missing_or_reset(self):
        for after in ({}, {1: 3}, {1: 2, float("inf"): 2}, {1: 4, float("inf"): 3}):
            with self.assertRaises(RuntimeError):
                lab.p95({1: 3, float("inf"): 3}, after)

    def test_conflict_reloads_version(self):
        obj = {"metadata": {"resourceVersion": "1", "annotations": {"count": "0"}}}
        fresh = {"metadata": {"resourceVersion": "2", "annotations": {"count": "1"}}}
        with patch.object(lab.scale, "api", side_effect=[lab.HTTPError("", 409, "", {}, None), fresh, {}]) as api:
            self.assertEqual(lab.increment(obj), 1)
            self.assertEqual(api.call_args.args[2]["metadata"], {"resourceVersion": "2", "annotations": {"count": "2"}})

    def test_other_errors_propagate(self):
        with patch.object(lab.scale, "api", side_effect=lab.HTTPError("", 403, "", {}, None)):
            with self.assertRaises(lab.HTTPError):
                lab.increment({"metadata": {"annotations": {"count": "0"}}})


if __name__ == "__main__":
    unittest.main(verbosity=2)
