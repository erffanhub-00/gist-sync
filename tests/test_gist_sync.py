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

from gist_sync import commands, github, menu  # noqa: E402
from gist_sync.local import gist_id_for_folder  # noqa: E402
from gist_sync.model import base_name_from_files, inspect_gist_folder  # noqa: E402


FAKE_GH = r'''#!/usr/bin/env python3
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import parse_qs, urlparse

state_path = Path(os.environ["FAKE_GH_STATE"])
remotes = Path(os.environ["FAKE_GH_REMOTES"])
log_path = Path(os.environ["FAKE_GH_LOG"])
args = sys.argv[1:]
with log_path.open("a", encoding="utf-8") as log:
    log.write(" ".join(args) + "\n")

def load():
    if state_path.exists():
        return json.loads(state_path.read_text(encoding="utf-8"))
    return {"next_id": 1, "gists": []}

def save(state):
    state_path.write_text(json.dumps(state), encoding="utf-8")

def git(*git_args, cwd=None):
    subprocess.run(["git", *git_args], cwd=cwd, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

state = load()
if args[:2] == ["auth", "status"]:
    print("fake-gh: authenticated")
    raise SystemExit(0)

if args and args[0] == "api":
    query = parse_qs(urlparse(args[1]).query)
    per_page = int(query.get("per_page", ["100"])[0])
    page = int(query.get("page", ["1"])[0])
    start = (page - 1) * per_page
    print(json.dumps(state["gists"][start:start + per_page]))
    raise SystemExit(0)

if args[:2] == ["gist", "list"]:
    result = []
    for gist in state["gists"]:
        item = dict(gist)
        item["files"] = [{"filename": name} for name in gist["files"]]
        result.append(item)
    print(json.dumps(result))
    raise SystemExit(0)

if args[:2] == ["gist", "create"]:
    files = []
    public = False
    description = ""
    index = 2
    while index < len(args):
        arg = args[index]
        if arg == "--public":
            public = True
        elif arg == "--desc":
            index += 1
            description = args[index]
        else:
            files.append(Path(arg))
        index += 1
    gist_id = f"{state['next_id']:032x}"
    state["next_id"] += 1
    remotes.mkdir(parents=True, exist_ok=True)
    bare = remotes / f"{gist_id}.git"
    git("init", "--bare", str(bare))
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp) / "work"
        git("init", str(work))
        for source in files:
            shutil.copy2(source, work / source.name)
        git("add", "-A", cwd=work)
        git("commit", "-m", "initial", cwd=work)
        git("branch", "-M", "main", cwd=work)
        git("remote", "add", "origin", str(bare), cwd=work)
        git("push", "-u", "origin", "main", cwd=work)
        git("--git-dir", str(bare), "symbolic-ref", "HEAD", "refs/heads/main")
    state["gists"].append({
        "id": gist_id,
        "description": description,
        "public": public,
        "files": {path.name: {"filename": path.name} for path in files},
    })
    save(state)
    print(f"https://gist.github.com/{gist_id}")
    raise SystemExit(0)

if args[:2] == ["gist", "clone"]:
    gist_id, target = args[2], Path(args[3])
    bare = remotes / f"{gist_id}.git"
    if not bare.exists():
        print("gist not found", file=sys.stderr)
        raise SystemExit(1)
    git("clone", str(bare), str(target))
    git(
        "remote", "set-url", "origin",
        f"https://gist.github.com/{gist_id}.git",
        cwd=target,
    )
    raise SystemExit(0)

if args[:2] == ["gist", "delete"]:
    gist_id = args[2]
    state["gists"] = [g for g in state["gists"] if g["id"] != gist_id]
    save(state)
    raise SystemExit(0)

print(f"unsupported fake gh call: {args}", file=sys.stderr)
raise SystemExit(2)
'''


class ModelTests(unittest.TestCase):
    def test_standard_single_and_bilingual_folders(self):
        with temp_dir() as tmp:
            folder = Path(tmp) / "useful-links"
            folder.mkdir()
            (folder / "useful-links-fa.md").write_text("fa", encoding="utf-8")
            inspected = inspect_gist_folder(folder)
            self.assertTrue(inspected.valid)
            self.assertEqual(inspected.languages, ("fa",))

            (folder / "useful-links-en.md").write_text("en", encoding="utf-8")
            inspected = inspect_gist_folder(folder)
            self.assertTrue(inspected.valid)
            self.assertEqual(inspected.languages, ("fa", "en"))

    def test_invalid_names_and_extra_files_are_reported(self):
        with temp_dir() as tmp:
            folder = Path(tmp) / "useful-links"
            folder.mkdir()
            (folder / "useful-links.md").write_text("plain", encoding="utf-8")
            (folder / "notes.txt").write_text("extra", encoding="utf-8")
            inspected = inspect_gist_folder(folder)
            self.assertFalse(inspected.valid)
            self.assertTrue(any("useful-links-fa.md" in e for e in inspected.errors))
            self.assertTrue(any("notes.txt" in e for e in inspected.errors))

    def test_base_name_from_standard_files(self):
        self.assertEqual(
            base_name_from_files(["useful-links-fa.md"]), "useful-links"
        )
        self.assertEqual(
            base_name_from_files(
                ["useful-links-en.md", "useful-links-fa.md"]
            ),
            "useful-links",
        )
        self.assertIsNone(base_name_from_files(["useful-links.md"]))
        self.assertIsNone(
            base_name_from_files(["one-fa.md", "two-en.md"])
        )


    def test_gist_id_is_read_from_https_remote(self):
        with temp_dir() as tmp:
            folder = Path(tmp) / "useful-links"
            folder.mkdir()
            subprocess.run(
                ["git", "init", str(folder)], check=True, capture_output=True
            )
            gist_id = "0123456789abcdef0123456789abcdef"
            subprocess.run(
                [
                    "git",
                    "remote",
                    "add",
                    "origin",
                    f"https://gist.github.com/{gist_id}.git",
                ],
                cwd=folder,
                check=True,
                capture_output=True,
            )
            self.assertEqual(gist_id_for_folder(folder), gist_id)


class FetchTests(unittest.TestCase):
    def test_fetch_uses_authenticated_endpoint_and_pages(self):
        first = [
            {"id": f"{i:032x}", "description": "", "files": {}, "public": False}
            for i in range(100)
        ]
        second = [
            {"id": f"{100:032x}", "description": "", "files": {}, "public": True}
        ]
        calls = []

        def fake_run(cmd):
            calls.append(cmd)
            page = 2 if cmd[-1].endswith("page=2") else 1
            return 0, json.dumps(first if page == 1 else second), ""

        with mock.patch.object(github, "run", side_effect=fake_run):
            gists = github.fetch_gists()
        self.assertEqual(len(gists), 101)
        self.assertTrue(all(call[-1].startswith("gists?") for call in calls))
        self.assertFalse(any("users/" in call[-1] for call in calls))


class IntegrationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(cleanup_tmp, self.tmp)
        base = Path(self.tmp.name)
        self.root = base / "root"
        self.root.mkdir()
        self.home = base / "home"
        self.home.mkdir()
        self.bin = base / "bin"
        self.bin.mkdir()
        self.install_fake_gh()
        self.state_path = base / "state.json"
        self.remotes = base / "remotes"
        self.log_path = base / "gh.log"
        self.log_path.write_text("", encoding="utf-8")
        # Deterministic git config on every platform: no CRLF
        # conversion, no dependence on the runner's global config.
        gitconfig = self.home / ".gitconfig"
        gitconfig.write_text(
            "[core]\n\tautocrlf = false\n"
            "[init]\n\tdefaultBranch = main\n",
            encoding="utf-8",
        )
        self.env = {
            **os.environ,
            "PATH": os.pathsep.join([str(self.bin), os.environ["PATH"]]),
            "HOME": str(self.home),
            # Windows: Path.home() and the config dir come from
            # these, not HOME.
            "USERPROFILE": str(self.home),
            "APPDATA": str(self.home / "AppData" / "Roaming"),
            "FAKE_GH_STATE": str(self.state_path),
            "FAKE_GH_REMOTES": str(self.remotes),
            "FAKE_GH_LOG": str(self.log_path),
            "GIT_AUTHOR_NAME": "Test User",
            "GIT_AUTHOR_EMAIL": "test@example.com",
            "GIT_COMMITTER_NAME": "Test User",
            "GIT_COMMITTER_EMAIL": "test@example.com",
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": str(gitconfig),
        }
        self.assert_fake_gh_answers()

    def install_fake_gh(self):
        """Fake gh that really executes on POSIX and on Windows.

        POSIX: an executable shebang script named gh.
        Windows: gh.py plus a gh.bat shim (a shebang script is not
        executable there, which previously let the real, logged-out
        gh answer instead). Product code resolves the shim through
        shutil.which/PATHEXT in gist_sync.gitutil.run.
        """
        if sys.platform == "win32":
            (self.bin / "gh.py").write_text(FAKE_GH, encoding="utf-8")
            (self.bin / "gh.bat").write_text(
                "@echo off\r\n"
                f'"{sys.executable}" "%~dp0gh.py" %*\r\n'
                "exit /b %ERRORLEVEL%\r\n",
                encoding="utf-8", newline="",
            )
        else:
            fake_gh = self.bin / "gh"
            fake_gh.write_text(FAKE_GH, encoding="utf-8")
            fake_gh.chmod(0o755)

    def assert_fake_gh_answers(self):
        """Fail loudly if anything but the fake gh answers.

        Uses the product's own run() so the Windows PATHEXT/shim
        resolution path is exercised exactly as in real use.
        """
        from gist_sync.gitutil import run as product_run

        resolved = shutil.which("gh", path=self.env["PATH"])
        self.assertIsNotNone(resolved, "gh not found on test PATH")
        self.assertEqual(
            Path(resolved).resolve().parent, self.bin.resolve(),
            f"gh resolves outside the fake bin dir: {resolved}",
        )
        with mock.patch.dict(os.environ, self.env):
            code, out, err = product_run(["gh", "auth", "status"])
        self.assertEqual(code, 0, out + err)
        self.assertIn("fake-gh: authenticated", out)

    def program_env(self):
        env = dict(self.env)
        remotes = sorted(self.remotes.glob("*.git")) if self.remotes.exists() else []
        env["GIT_CONFIG_COUNT"] = str(len(remotes))
        for index, bare in enumerate(remotes):
            gist_id = bare.name[:-4]
            env[f"GIT_CONFIG_KEY_{index}"] = f"url.{bare}.insteadOf"
            env[f"GIT_CONFIG_VALUE_{index}"] = (
                f"https://gist.github.com/{gist_id}.git"
            )
        return env

    def run_program(self, *args, root=None):
        return subprocess.run(
            [
                sys.executable,
                str(REPO / "gist_sync.py"),
                "--root",
                str(root or self.root),
                *args,
            ],
            cwd=REPO,
            env=self.program_env(),
            text=True,
            capture_output=True,
            timeout=60,
        )

    def make_folder(self, name="useful-links", languages=("fa",), root=None):
        folder = (root or self.root) / name
        folder.mkdir(parents=True)
        for language in languages:
            (folder / f"{name}-{language}.md").write_text(
                f"# {name} {language}\n", encoding="utf-8"
            )
        return folder

    def state(self):
        return json.loads(self.state_path.read_text(encoding="utf-8"))

    def remote_files(self, gist_id):
        result = subprocess.run(
            [
                "git",
                "--git-dir",
                str(self.remotes / f"{gist_id}.git"),
                "ls-tree",
                "-r",
                "--name-only",
                "HEAD",
            ],
            env=self.env,
            text=True,
            capture_output=True,
            check=True,
        )
        return result.stdout.splitlines()

    def create_single(self):
        folder = self.make_folder()
        result = self.run_program(
            "create", "useful-links", "--secret", "--desc", "Useful links", "--yes"
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        gist = self.state()["gists"][0]
        return folder, gist

    def test_create_single_then_add_second_language_to_same_gist(self):
        folder, gist = self.create_single()
        self.assertFalse(gist["public"])
        self.assertEqual(self.remote_files(gist["id"]), ["useful-links-fa.md"])
        self.assertTrue((folder / ".git").exists())

        (folder / "useful-links-en.md").write_text(
            "# Useful links\n", encoding="utf-8"
        )
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(len(self.state()["gists"]), 1)
        self.assertEqual(
            self.remote_files(gist["id"]),
            ["useful-links-en.md", "useful-links-fa.md"],
        )

    def test_secret_gist_is_listed_and_cloned_into_standard_folder(self):
        _folder, gist = self.create_single()
        result = self.run_program("list")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("useful-links [FA, secret]", result.stdout)
        self.assertIn("api gists?", self.log_path.read_text(encoding="utf-8"))

        other_root = Path(self.tmp.name) / "other-root"
        other_root.mkdir()
        result = self.run_program("clone", "--yes", root=other_root)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(
            (other_root / "useful-links" / "useful-links-fa.md").exists()
        )
        self.assertEqual(gist["id"], self.state()["gists"][0]["id"])

    def test_invalid_new_folder_and_loose_root_file_are_not_created(self):
        folder = self.root / "useful-links"
        folder.mkdir()
        (folder / "useful-links.md").write_text("plain", encoding="utf-8")
        result = self.run_program("create", "useful-links")
        self.assertEqual(result.returncode, 1)
        self.assertIn("useful-links-fa.md", result.stdout + result.stderr)
        self.assertFalse(self.state_path.exists())
        self.assertTrue((folder / "useful-links.md").exists())

        (self.root / "loose.md").write_text("loose", encoding="utf-8")
        result = self.run_program("status")
        self.assertEqual(result.returncode, 1)
        self.assertIn("loose.md", result.stdout)
        self.assertIn("directly in the root", result.stdout)

    def test_wrong_new_language_name_blocks_sync_until_fixed(self):
        folder, gist = self.create_single()
        wrong = folder / "useful-links-english.md"
        wrong.write_text("# Useful links\n", encoding="utf-8")
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 1)
        self.assertIn("useful-links-en.md", result.stdout + result.stderr)
        self.assertEqual(self.remote_files(gist["id"]), ["useful-links-fa.md"])

        wrong.rename(folder / "useful-links-en.md")
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("useful-links-en.md", self.remote_files(gist["id"]))

    def remote_edit(self, gist_id, text):
        work = Path(self.tmp.name) / f"remote-{text.strip()}"
        subprocess.run(
            ["git", "clone", str(self.remotes / f"{gist_id}.git"), str(work)],
            env=self.env,
            check=True,
            capture_output=True,
        )
        (work / "useful-links-fa.md").write_text(text, encoding="utf-8")
        subprocess.run(["git", "add", "-A"], cwd=work, env=self.env, check=True)
        subprocess.run(
            ["git", "commit", "-m", "remote edit"],
            cwd=work,
            env=self.env,
            check=True,
            capture_output=True,
        )
        subprocess.run(
            ["git", "push"], cwd=work, env=self.env, check=True,
            capture_output=True,
        )

    def test_website_edit_is_pulled(self):
        folder, gist = self.create_single()
        self.remote_edit(gist["id"], "# edited on website\n")
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(
            (folder / "useful-links-fa.md").read_text(encoding="utf-8"),
            "# edited on website\n",
        )

    def test_diverged_change_fails_without_overwriting_local(self):
        folder, gist = self.create_single()
        (folder / "useful-links-fa.md").write_text(
            "# local edit\n", encoding="utf-8"
        )
        self.remote_edit(gist["id"], "# remote edit\n")
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 1)
        self.assertIn("changed both here and on GitHub", result.stdout)
        self.assertEqual(
            (folder / "useful-links-fa.md").read_text(encoding="utf-8"),
            "# local edit\n",
        )


    def test_auto_creates_valid_new_folder(self):
        self.make_folder(languages=("fa", "en"))
        result = self.run_program("auto", "--yes")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        gist = self.state()["gists"][0]
        self.assertFalse(gist["public"])
        self.assertEqual(
            self.remote_files(gist["id"]),
            ["useful-links-en.md", "useful-links-fa.md"],
        )

    def test_auto_reports_invalid_folder_and_loose_file(self):
        folder = self.root / "useful-links"
        folder.mkdir()
        (folder / "useful-links.md").write_text("plain", encoding="utf-8")
        (self.root / "loose.md").write_text("loose", encoding="utf-8")
        result = self.run_program("auto", "--yes")
        self.assertEqual(result.returncode, 1)
        self.assertIn("Blocked / unknown", result.stdout)
        self.assertIn("loose.md", result.stdout)
        self.assertFalse(self.state_path.exists())

    def test_existing_tracked_file_can_still_sync(self):
        folder, gist = self.create_single()
        subprocess.run(
            ["git", "mv", "useful-links-fa.md", "legacy-name.md"],
            cwd=folder,
            env=self.env,
            check=True,
            capture_output=True,
        )
        subprocess.run(
            ["git", "commit", "-m", "legacy rename"],
            cwd=folder,
            env=self.env,
            check=True,
            capture_output=True,
        )
        subprocess.run(
            ["git", "push"], cwd=folder, env=self.program_env(), check=True,
            capture_output=True,
        )
        (folder / "legacy-name.md").write_text("# legacy edit\n", encoding="utf-8")
        status = self.run_program("status")
        self.assertNotIn("LEGACY", status.stdout + status.stderr)
        result = self.run_program("sync", "--yes")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.remote_files(gist["id"]), ["legacy-name.md"])

    def test_saved_base_dir_is_still_read(self):
        config_dir = self.home / ".config" / "gist-sync"
        config_dir.mkdir(parents=True)
        (config_dir / "config.json").write_text(
            json.dumps({"base_dir": str(self.root)}), encoding="utf-8"
        )
        result = subprocess.run(
            [sys.executable, str(REPO / "gist_sync.py"), "status"],
            cwd=REPO,
            env=self.env,
            text=True,
            capture_output=True,
            timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn(f"Using root: {self.root.resolve()}", result.stdout)

    def test_setup_root_fetches_all_gists(self):
        self.create_single()
        other_root = Path(self.tmp.name) / "setup-root"
        result = self.run_program("setup", str(other_root), "--yes", root=other_root)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(
            (other_root / "useful-links" / "useful-links-fa.md").exists()
        )

    def test_auto_without_confirmation_changes_nothing(self):
        # No --yes and no terminal: the plan is shown, nothing runs.
        self.make_folder()
        result = self.run_program("auto")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Plan", result.stdout)
        self.assertIn("Cancelled. Nothing was changed.", result.stdout)
        self.assertFalse(self.state_path.exists())

    def test_dry_run_shows_plan_and_changes_nothing(self):
        self.make_folder()
        result = self.run_program("auto", "--dry-run")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("Dry run: nothing was changed.", result.stdout)
        self.assertFalse(self.state_path.exists())

    def test_existing_gist_clones_without_folder_question(self):
        gist = {
            "id": "0123456789abcdef0123456789abcdef",
            "description": "",
            "files": ["old-name.md"],
            "public": True,
        }
        with mock.patch.object(commands, "run", return_value=(0, "", "")) as run:
            result = commands.clone_one_gist(gist, self.root, present={})
        self.assertEqual(result, "cloned")
        self.assertEqual(run.call_args.args[0][-1], str(self.root / "old-name"))

    def test_menu_create_uses_valid_folder_in_root(self):
        folder = self.make_folder()
        calls = []
        with mock.patch.object(menu, "pick_from_list", return_value=0), \
                mock.patch.object(menu, "ask_yes_no", return_value=True), \
                mock.patch.object(
                    menu, "ask_public_or_secret", return_value=True
                ), \
                mock.patch.object(
                    menu, "ask_description", return_value="Links"
                ), \
                mock.patch.object(
                    menu,
                    "create_gist_from_folder",
                    side_effect=lambda *args: calls.append(args) or 0,
                ):
            menu.menu_create(object(), self.root)
        self.assertEqual(calls, [(folder, True, "Links", self.root)])


if __name__ == "__main__":
    unittest.main()
