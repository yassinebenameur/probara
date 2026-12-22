import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[3] / "scripts/release/publish-helm-oci.sh"
# "push" fails until it has been called FAILURES + 1 times.
HELM = """#!/bin/sh
echo "$1" >>calls
case "$1" in
  package) touch dist/helm/probara-1.2.3.tgz ;;
  push) [ "$(grep -c push calls)" -gt "$FAILURES" ] ;;
esac
"""


class ChartPushTest(unittest.TestCase):
    def publish(self, failures):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "helm/monitoring-platform").mkdir(parents=True)
            (root / "helm/monitoring-platform/Chart.yaml").write_text("name: probara\n")
            (root / "bin").mkdir()
            (root / "bin/helm").write_text(HELM)
            (root / "bin/helm").chmod(0o755)
            env = {**os.environ, "PATH": f"{root / 'bin'}:{os.environ['PATH']}", "GHCR_OWNER": "o",
                   "FAILURES": str(failures), "HELM_PUSH_RETRY_DELAY": "0"}
            result = subprocess.run(["bash", str(SCRIPT), "1.2.3"], cwd=root, env=env,
                                    capture_output=True, text=True)
            return result, (root / "calls").read_text().split()

    def test_retries_the_same_package(self):
        result, calls = self.publish(failures=2)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, ["package", "push", "push", "push"])

    def test_gives_up_so_the_release_is_not_tagged(self):
        result, calls = self.publish(failures=99)
        self.assertEqual(result.returncode, 1)
        self.assertEqual(calls.count("push"), 5)
        self.assertNotIn("Published", result.stdout)


if __name__ == "__main__":
    unittest.main()
