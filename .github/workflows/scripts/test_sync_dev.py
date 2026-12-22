import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[3] / "scripts/release/sync-dev-with-main.sh"
ENV = {**os.environ, "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
       "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
       "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"}


class SyncDevTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.origin, self.work, self.ci = (Path(tmp.name) / n for n in ("origin", "work", "ci"))
        self.git(None, "init", "-q", "--bare", "-b", "main", str(self.origin))
        self.git(None, "clone", "-q", str(self.origin), str(self.work))
        self.git(self.work, "checkout", "-q", "-b", "dev")
        self.commit("CHANGELOG.md", "alpha.1", "chore(release): alpha.1")
        self.git(self.work, "checkout", "-q", "-b", "main")
        # What a promotion leaves on main: a merge commit, then the bump.
        self.git(self.work, "commit", "-q", "--allow-empty", "-m", "Merge pull request")
        self.commit("CHANGELOG.md", "stable", "chore(release): stable")
        self.git(self.work, "push", "-q", "origin", "main", "dev")
        self.git(None, "clone", "-q", str(self.origin), str(self.ci))

    def git(self, cwd, *args):
        return subprocess.run(["git", *args], cwd=cwd, env=ENV, check=True,
                              capture_output=True, text=True).stdout.strip()

    def commit(self, name, text, message):
        (self.work / name).write_text(text)
        self.git(self.work, "add", name)
        self.git(self.work, "commit", "-q", "-m", message)

    def push_dev(self, name, text):
        self.git(self.work, "checkout", "-q", "dev")
        self.commit(name, text, "feat: more")
        self.git(self.work, "push", "-q", "origin", "dev")

    def ref(self, name):
        return self.git(self.origin, "rev-parse", name)

    def sync(self):
        return subprocess.run(["bash", str(SCRIPT)], cwd=self.ci, env=ENV,
                              capture_output=True, text=True)

    def test_fast_forwards_then_has_nothing_to_do(self):
        self.assertEqual(self.sync().returncode, 0)
        self.assertEqual(self.ref("dev"), self.ref("main"))
        self.assertIn("already contains main", self.sync().stdout)

    def test_merges_when_dev_moved(self):
        self.push_dev("feature", "x")
        dev = self.ref("dev")
        self.assertEqual(self.sync().returncode, 0)
        self.assertEqual(self.git(self.origin, "log", "-1", "--format=%P", "dev"),
                         f"{dev} {self.ref('main')}")
        # release.yml skips "chore(release):" heads, which would drop dev's next prerelease.
        self.assertFalse(self.git(self.origin, "log", "-1", "--format=%s", "dev").startswith("chore(release):"))

    def test_conflict_fails_and_leaves_dev_alone(self):
        self.push_dev("CHANGELOG.md", "alpha.2")
        dev = self.ref("dev")
        result = self.sync()
        self.assertEqual(result.returncode, 1)
        self.assertIn("::error", result.stdout)
        self.assertIn("CHANGELOG.md", result.stdout)
        self.assertEqual(self.ref("dev"), dev)

    def test_retries_when_dev_moves_during_the_sync(self):
        # Rejects the first push the way a concurrent one would.
        hook = self.origin / "hooks/pre-receive"
        hook.write_text('#!/bin/sh\n[ -e seen ] || { touch seen; exit 1; }\n')
        hook.chmod(0o755)
        result = self.sync()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("rejected (attempt 1)", result.stderr)
        self.assertEqual(self.ref("dev"), self.ref("main"))


if __name__ == "__main__":
    unittest.main()
