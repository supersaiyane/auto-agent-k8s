"""Check the Helm runner's signed approval sequence without a cluster or network."""
import json
from pathlib import Path
import subprocess
import unittest
from urllib.parse import parse_qs


class ApprovalSequence(unittest.TestCase):
    def test_signed_actions_keep_the_original_target(self):
        runner = Path(__file__).with_name("e2e-kind.sh").read_text()
        helper = runner[runner.index("slack_press() {"):runner.index("jobs_made() {")]
        actions = runner[runner.index("# TEST-02:"):runner.index("JOBS=$(k", runner.index("# TEST-02:"))]
        calls = [line for line in actions.splitlines() if "slack_press" in line]
        # fd 3 captures the submitted form even for calls redirected to /dev/null.
        shell = """
set -eu
exec 3>&1
APPROVAL_ID=original
REVOKED_ID=revoked
FRESH_ID=fresh
STALE_ID=stale
APPROVER_ID=test
SIGNING_SECRET=synthetic
curl() {
    while [ "$#" -gt 0 ]; do
        if [ "$1" = --data-binary ]; then
            printf '%s\\n' "$2" >&3
            return 0
        fi
        shift
    done
    exit 1
}
"""
        result = subprocess.run(["sh", "-c", shell + helper + "\n".join(calls)
                                 + '\ntest "$APPROVAL_ID" = original'],
                                capture_output=True, text=True)
        bodies = [json.loads(parse_qs(line)["payload"][0]) for line in result.stdout.splitlines()]
        self.assertEqual([body["actions"][0]["value"] for body in bodies],
                         ["revoked", "revoked", "fresh", "fresh", "original", "original", "stale"])
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
