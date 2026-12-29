"""v2.1 behavior: scan/plan/confirm safety and blocked states."""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

REPO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO))
sys.path.insert(0, str(Path(__file__).resolve().parent))

from harness import cleanup_tmp, temp_dir  # noqa: E402

from gist_sync import engine, github, ui  # noqa: E402
from gist_sync.engine import Action, RootLock, scan_root  # noqa: E402
from gist_sync.github import safe_folder_name  # noqa: E402
from gist_sync.menu import _remove_local_folder  # noqa: E402

ENV = {
    **os.environ,
    "GIT_AUTHOR_NAME": "Test User",
    "GIT_AUTHOR_EMAIL": "test@example.com",
    "GIT_COMMITTER_NAME": "Test User",
    "GIT_COMMITTER_EMAIL": "test@example.com",
    "GIT_CONFIG_NOSYSTEM": "1",
}


def git(*args, cwd=None):
    subprocess.run(["git", *args], cwd=cwd, env=ENV, check=True,
                   capture_output=True)


class SafeNameTests(unittest.TestCase):
    def gist(self, files, gid="a" * 32):
        return {"id": gid, "files": files, "public": True}

    def test_standard_name_kept(self):
        self.assertEqual(
            safe_folder_name(self.gist(["useful-links-fa.md"])),
            "useful-links")

    def test_collision_gets_id_suffix(self):
        name = safe_folder_name(
            self.gist(["useful-links-fa.md"]), {"useful-links"})
        self.assertEqual(name, "useful-links-aaaaaaaa")

    def test_case_only_collision(self):
        name = safe_folder_name(
            self.gist(["Notes.md"]), {"notes"})
        self.assertTrue(name.startswith("Notes-"))

    def test_windows_reserved_and_hidden(self):
        self.assertTrue(
            safe_folder_name(self.gist(["CON.md"])).startswith("gist-"))
        hidden = safe_folder_name(self.gist([".hidden.md"]))
        self.assertFalse(hidden.startswith("."))


class FetchTests(unittest.TestCase):
    def test_dedupe_across_pages(self):
        page = [{"id": f"{i:032x}", "files": {}, "public": True}
                for i in range(100)]
        calls = {"n": 0}

        def fake_run(cmd):
            calls["n"] += 1
            return 0, json.dumps(page if calls["n"] == 1 else page[:1]), ""

        with mock.patch.object(github, "run", side_effect=fake_run):
            self.assertEqual(len(github.fetch_gists()), 100)

    def test_error_reported_not_masked(self):
        with mock.patch.object(
                github, "run",
                return_value=(1, "", "HTTP 403: rate limit exceeded")):
            self.assertIsNone(github.fetch_gists())


class PromptTests(unittest.TestCase):
    def test_no_tty_means_no(self):
        with mock.patch.object(ui.sys.stdin, "isatty", return_value=False):
            self.assertFalse(ui.ask_yes_no("Run?", default=True))

    def test_invalid_input_never_means_yes(self):
        with mock.patch.object(ui.sys.stdin, "isatty", return_value=True), \
                mock.patch("builtins.input", side_effect=["maybe"] * 3):
            self.assertFalse(ui.ask_yes_no("Run?", default=True))

    def test_plan_toggle_then_confirm(self):
        actions = [Action("push", "one"), Action("push", "two")]
        answers = iter(["2", ""])
        with mock.patch.object(ui.sys.stdin, "isatty", return_value=True), \
                mock.patch("builtins.input",
                           side_effect=lambda _p: next(answers)):
            self.assertTrue(ui.confirm_plan(actions, lambda a: None))
        self.assertTrue(actions[0].selected)
        self.assertFalse(actions[1].selected)


class LockTests(unittest.TestCase):
    def test_second_run_blocked_and_stale_recovered(self):
        with temp_dir() as tmp:
            root = Path(tmp)
            first = RootLock(root)
            self.assertTrue(first.acquire())
            second = RootLock(root)
            self.assertFalse(second.acquire())
            first.release()
            # Stale lock from a dead pid is taken over.
            (root / engine.LOCK_NAME).write_text("999999 old\n")
            third = RootLock(root)
            self.assertTrue(third.acquire())
            third.release()


class ScanTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(cleanup_tmp, self.tmp)
        base = Path(self.tmp.name)
        self.root = base / "root"
        self.root.mkdir()
        self.remotes = base / "remotes"
        self.remotes.mkdir()
        gitconfig = base / ".gitconfig"
        gitconfig.write_text(
            "[core]\n\tautocrlf = false\n"
            "[init]\n\tdefaultBranch = main\n",
            encoding="utf-8",
        )
        self._env_patch = mock.patch.dict(
            os.environ, {**ENV, "GIT_CONFIG_GLOBAL": str(gitconfig)})
        self._env_patch.start()
        self.addCleanup(self._env_patch.stop)
        self.counter = 0

    def make_clone(self, name="useful-links", files=None):
        self.counter += 1
        gid = f"{self.counter:032x}"
        bare = self.remotes / f"{gid}.git"
        git("init", "--bare", str(bare))
        work = Path(self.tmp.name) / f"seed-{name}-{self.counter}"
        git("init", str(work))
        for fname, text in (files or {f"{name}-fa.md": "# hi\n"}).items():
            target = work / fname
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(text, encoding="utf-8")
        git("add", "-A", cwd=work)
        git("commit", "-m", "initial", cwd=work)
        git("branch", "-M", "main", cwd=work)
        git("remote", "add", "origin", str(bare), cwd=work)
        git("push", "-u", "origin", "main", cwd=work)
        git("--git-dir", str(bare), "symbolic-ref", "HEAD",
            "refs/heads/main")
        folder = self.root / name
        git("clone", str(bare), str(folder))
        git("remote", "set-url", "origin",
            f"https://gist.github.com/{gid}.git", cwd=folder)
        # Redirect the gist URL to the local bare remote for fetch/push.
        entries = sorted(self.remotes.glob("*.git"))
        os.environ["GIT_CONFIG_COUNT"] = str(len(entries))
        for i, path in enumerate(entries):
            os.environ[f"GIT_CONFIG_KEY_{i}"] = f"url.{path}.insteadOf"
            os.environ[f"GIT_CONFIG_VALUE_{i}"] = (
                f"https://gist.github.com/{path.name[:-4]}.git")
        gist = {"id": gid, "files": list(files or {f"{name}-fa.md": ""}),
                "public": True}
        return folder, gist

    def test_clean_is_up_to_date_and_dirty_is_plan(self):
        folder, gist = self.make_clone()
        scan = scan_root(self.root, [gist])
        self.assertEqual(scan.up_to_date, ["useful-links"])
        (folder / "useful-links-fa.md").write_text("# edit\n")
        scan = scan_root(self.root, [gist])
        self.assertEqual([a.kind for a in scan.actions], ["commit-push"])
        self.assertIn("changed: useful-links-fa.md",
                      scan.actions[0].detail)

    def test_whitespace_only_not_committed(self):
        folder, gist = self.make_clone()
        (folder / "useful-links-fa.md").write_text("# hi   \n")
        scan = scan_root(self.root, [gist])
        self.assertEqual(scan.actions, [])
        self.assertTrue(any("whitespace" in n for n in scan.notes))

    def test_offline_is_unknown_not_up_to_date(self):
        folder, gist = self.make_clone()
        os.environ["GIT_CONFIG_COUNT"] = "0"  # fetch now really fails
        scan = scan_root(self.root, [gist])
        self.assertEqual(scan.up_to_date, [])
        self.assertTrue(any("unknown" in r
                            for b in scan.blocked for r in b.reasons))

    def test_orphan_and_duplicate_blocked(self):
        folder, gist = self.make_clone()
        scan = scan_root(self.root, [])  # gist gone from GitHub
        self.assertTrue(any("orphan" in r
                            for b in scan.blocked for r in b.reasons))
        copy = self.root / "copy-links"
        shutil.copytree(folder, copy)
        scan = scan_root(self.root, [gist])
        self.assertEqual(scan.actions, [])
        self.assertEqual(len(scan.blocked), 2)

    def test_detached_and_merge_blocked(self):
        folder, gist = self.make_clone()
        git("checkout", "--detach", "HEAD", cwd=folder)
        scan = scan_root(self.root, [gist])
        self.assertTrue(any("detached" in r
                            for b in scan.blocked for r in b.reasons))
        git("checkout", "main", cwd=folder)
        (folder / ".git" / "MERGE_HEAD").write_text("0" * 40 + "\n")
        scan = scan_root(self.root, [gist])
        self.assertTrue(any("merge" in r
                            for b in scan.blocked for r in b.reasons))

    def test_secret_in_subfolder_and_unpushed_blocked(self):
        folder, gist = self.make_clone(files={
            "useful-links-fa.md": "# hi\n",
            "sub/notes.md": "x\n"})
        (folder / "sub" / "notes.md").write_text(
            "token ghp_" + "A" * 30 + "\n")
        scan = scan_root(self.root, [gist])
        self.assertTrue(any("secret" in r
                            for b in scan.blocked for r in b.reasons))

        folder2, gist2 = self.make_clone("other-links")
        (folder2 / "other-links-fa.md").write_text(
            "ghp_" + "B" * 30 + "\n")
        git("add", "-A", cwd=folder2)
        git("commit", "-m", "oops", cwd=folder2)
        scan = scan_root(self.root, [gist, gist2], only_name="other-links")
        self.assertTrue(any("secret" in r
                            for b in scan.blocked for r in b.reasons))

    def test_relink_and_restore_actions(self):
        _folder, gist = self.make_clone()
        # Simulate interrupted create: folder unlinked, gist exists.
        shutil.rmtree(self.root / "useful-links" / ".git")
        scan = scan_root(self.root, [gist])
        self.assertEqual([a.kind for a in scan.actions], ["relink"])

        tmp = self.root / ".gist-sync-tmp-new-links"
        tmp.mkdir()
        (tmp / ".gist-sync-marker").write_text("gist-sync\n")
        (tmp / "new-links-fa.md").write_text("# hi\n")
        scan = scan_root(self.root, [gist])
        kinds = {a.kind for a in scan.actions}
        self.assertIn("restore", kinds)

    def test_recheck_skips_changed_item(self):
        folder, gist = self.make_clone()
        (folder / "useful-links-fa.md").write_text("# edit\n")
        scan = scan_root(self.root, [gist])
        (folder / "useful-links-fa.md").write_text("# sneaky\n")
        (folder / "extra.md").write_text("new\n")
        failures = engine.execute_plan(scan.actions, self.root)
        self.assertEqual(failures, 1)

    def test_delete_protection_keeps_dirty_folder(self):
        folder, gist = self.make_clone()
        (folder / "useful-links-fa.md").write_text("# unsaved\n")
        self.assertFalse(_remove_local_folder(self.root, gist))
        self.assertTrue(folder.exists())
        self.assertTrue(_remove_local_folder(self.root, gist, force=True))
        self.assertFalse(folder.exists())

    def test_sync_one_only_scans_named(self):
        _f1, g1 = self.make_clone()
        folder2, g2 = self.make_clone("other-links")
        (folder2 / "other-links-fa.md").write_text("# edit\n")
        scan = scan_root(self.root, [g1, g2], only_name="useful-links")
        self.assertEqual(scan.actions, [])
        self.assertEqual(scan.up_to_date, ["useful-links"])


if __name__ == "__main__":
    unittest.main()
