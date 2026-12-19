import subprocess
import tempfile
import unittest
from pathlib import Path

from gist_sync.local import (
    gist_remote_id,
    local_gists,
    scan_for_secrets,
    sync_one,
)
from gist_sync.menu import _remove_local_folder
from gist_sync.output import sanitize


def make_repo(path, remote=None):
    path.mkdir(parents=True)
    subprocess.run(["git", "init", "-q"], cwd=path, check=True)
    if remote:
        subprocess.run(
            ["git", "remote", "add", "origin", remote],
            cwd=path,
            check=True,
        )


class SecurityTests(unittest.TestCase):
    def test_sanitize_strips_escapes(self):
        self.assertEqual(sanitize("a\x1b]52;c;x\x07b"), "a]52;c;xb")

    def test_non_gist_repo_skipped_by_sync(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / "other"
            make_repo(repo, "https://github.com/someone/other.git")
            self.assertIsNone(gist_remote_id(repo))
            self.assertEqual(sync_one(repo), "skip")

    def test_gist_remote_recognized(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / "guide"
            gist_id = "a" * 32
            make_repo(repo, f"https://gist.github.com/user/{gist_id}.git")
            self.assertEqual(gist_remote_id(repo), gist_id)

    def test_delete_never_removes_unowned_folder(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            victim = root / "my-guide"
            victim.mkdir()
            (victim / "keep.txt").write_text("keep", encoding="utf-8")
            gist = {"id": "b" * 32, "files": ["my-guide.md"]}
            self.assertFalse(_remove_local_folder(root, gist))
            self.assertTrue((victim / "keep.txt").exists())

    def test_secret_scan_names_and_content(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / ".env").write_text("X=1", encoding="utf-8")
            (root / "notes.md").write_text(
                "token ghp_" + "A" * 30, encoding="utf-8"
            )
            (root / "clean.md").write_text("hello", encoding="utf-8")
            hits = scan_for_secrets(list(root.iterdir()))
            self.assertIn(".env", hits)
            self.assertIn("notes.md", hits)
            self.assertNotIn("clean.md", hits)

    def test_symlinked_folder_not_listed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            real = root / "real"
            make_repo(real)
            link = root / "link"
            try:
                link.symlink_to(real, target_is_directory=True)
            except OSError:
                self.skipTest("symlinks unavailable")
            self.assertNotIn(link, local_gists(root))


if __name__ == "__main__":
    unittest.main()
