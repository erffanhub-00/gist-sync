"""Scan -> plan -> confirm -> execute -> verify.

Nothing in this module changes anything during the scan. The scan
classifies every gist folder and every GitHub gist as ready (an
action for the plan), up to date, or blocked/unknown with the exact
reason. Actions run only after the user confirms the plan, each one
is rechecked against the approved state right before it runs, and
the result is verified before success is reported.
"""

import os
import shutil
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from datetime import datetime
from pathlib import Path

from .github import folder_name_for_gist, safe_folder_name
from .gitutil import commit_count, head_sha, last_line, run, upstream_sha
from .local import (
    gist_remote_id,
    local_gists,
    new_file_errors,
    scan_for_secrets,
    scan_unpushed,
    unlinked_folders,
)
from .model import child_folders, inspect_gist_folder, loose_root_files
from .output import error, fail, info, ok, skip

MAX_WORKERS = 8
LOCK_NAME = ".gist-sync.lock"
LOCK_STALE_SECONDS = 2 * 60 * 60
TMP_PREFIX = ".gist-sync-tmp-"


# ---------------------------------------------------------------- lock

class RootLock:
    """One gist-sync run per root at a time."""

    def __init__(self, root):
        self.path = Path(root) / LOCK_NAME
        self.acquired = False

    def _holder_alive(self):
        try:
            pid = int(self.path.read_text(encoding="utf-8").split()[0])
        except (OSError, ValueError, IndexError):
            return False
        if pid == os.getpid():
            return True
        if sys.platform == "win32":
            try:
                age = time.time() - self.path.stat().st_mtime
            except OSError:
                return False
            return age < LOCK_STALE_SECONDS
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return False
        except PermissionError:
            return True
        except OSError:
            return False
        return True

    def acquire(self):
        for _ in range(2):
            try:
                fd = os.open(self.path, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
            except FileExistsError:
                try:
                    stale = (
                        time.time() - self.path.stat().st_mtime
                        > LOCK_STALE_SECONDS
                    )
                except OSError:
                    stale = True
                if stale or not self._holder_alive():
                    info("Removing a stale gist-sync lock from an old run.")
                    self.path.unlink(missing_ok=True)
                    continue
                error(
                    "Another gist-sync run is already working on this "
                    f"root ({self.path}). Wait for it to finish; if no "
                    "run is active, delete that lock file and retry."
                )
                return False
            except OSError as exc:
                error(f"Could not create the lock file: {exc}")
                return False
            with os.fdopen(fd, "w", encoding="utf-8") as handle:
                handle.write(f"{os.getpid()} {datetime.now():%Y-%m-%d %H:%M}\n")
            self.acquired = True
            return True
        return False

    def release(self):
        if self.acquired:
            self.path.unlink(missing_ok=True)
            self.acquired = False

    def __enter__(self):
        return self if self.acquire() else None

    def __exit__(self, *exc):
        self.release()
        return False


# ---------------------------------------------------------------- model

@dataclass
class Action:
    kind: str            # clone | pull | push | commit-push | create | relink | restore
    name: str
    detail: list = field(default_factory=list)
    path: Path = None
    gist: dict = None
    target_name: str = None
    expected_head: str = None
    expected_upstream: str = None
    expected_dirty: frozenset = frozenset()
    snapshot: tuple = ()
    selected: bool = True

    def label(self):
        verbs = {
            "clone": "clone from GitHub",
            "pull": "pull updates from GitHub",
            "push": "push commits to GitHub",
            "commit-push": "commit local changes and push",
            "create": "create a new gist on GitHub",
            "relink": "relink this folder to its gist on GitHub",
            "restore": "restore the folder left aside by an interrupted create",
        }
        return f"{self.name}: {verbs.get(self.kind, self.kind)}"


@dataclass
class Blocked:
    name: str
    reasons: list


@dataclass
class Scan:
    actions: list = field(default_factory=list)
    blocked: list = field(default_factory=list)
    up_to_date: list = field(default_factory=list)
    notes: list = field(default_factory=list)


def _snapshot(folder):
    items = []
    for entry in sorted(Path(folder).iterdir(), key=lambda p: p.name):
        if entry.is_file() and not entry.is_symlink():
            stat = entry.stat()
            items.append((entry.name, stat.st_size, stat.st_mtime_ns))
    return tuple(items)


def _dirty_lines(path):
    code, out, err = run(["git", "status", "--porcelain"], cwd=path)
    if code != 0:
        return None, last_line(err)
    return [line for line in out.splitlines() if line.strip()], ""


def _describe_dirty(lines):
    described = []
    for line in lines:
        code, name = line[:2], line[3:].strip().strip('"')
        if code == "??":
            described.append(f"new file: {name}")
        elif "D" in code:
            described.append(f"deleted: {name}")
        elif "R" in code:
            described.append(f"renamed: {name}")
        else:
            described.append(f"changed: {name}")
    return described


def _in_progress_state(path):
    git_dir = Path(path) / ".git"
    for marker, label in (
        ("MERGE_HEAD", "a merge is in progress"),
        ("CHERRY_PICK_HEAD", "a cherry-pick is in progress"),
        ("REVERT_HEAD", "a revert is in progress"),
        ("rebase-merge", "a rebase is in progress"),
        ("rebase-apply", "a rebase is in progress"),
    ):
        if (git_dir / marker).exists():
            return label
    return None


def _classify_linked(path, gist_ids, duplicate_ids):
    """Return (Action|None, Blocked|None, note|None) for one clone."""
    name = path.name
    gist_id = gist_remote_id(path)
    if gist_id is None:
        return None, Blocked(name, [
            "this folder is a git repo but its origin is not a gist; "
            "it is never touched"]), None
    if gist_id in duplicate_ids:
        others = ", ".join(sorted(duplicate_ids[gist_id]))
        return None, Blocked(name, [
            f"two local folders are linked to the same gist ({others}); "
            "neither is synced until you remove or rename one"]), None
    if gist_ids is not None and gist_id not in gist_ids:
        return None, Blocked(name, [
            "this gist no longer exists on GitHub (orphan folder); "
            "nothing is pushed or deleted automatically"]), None
    state = _in_progress_state(path)
    if state:
        return None, Blocked(name, [
            f"{state}; finish or abort it first, then run again"]), None
    code, branch, _ = run(
        ["git", "symbolic-ref", "--quiet", "--short", "HEAD"], cwd=path)
    if code != 0:
        return None, Blocked(name, [
            "detached HEAD (not on a branch); check out the gist "
            "branch first"]), None

    dirty, err = _dirty_lines(path)
    if dirty is None:
        return None, Blocked(name, [f"could not read git status: {err}"]), None

    code, _out, err = run(["git", "fetch", "--quiet"], cwd=path)
    fetched = code == 0
    head = head_sha(path)
    upstream = upstream_sha(path)
    ahead = behind = None
    if upstream:
        code, out, _ = run(
            ["git", "rev-list", "--left-right", "--count", "HEAD...@{u}"],
            cwd=path)
        if code == 0:
            ahead, behind = (int(n) for n in out.split())

    if not fetched and upstream:
        return None, Blocked(name, [
            "could not reach GitHub (fetch failed), so the real state "
            f"is unknown: {last_line(err)}"]), None

    naming = new_file_errors(path, dirty)
    if naming:
        return None, Blocked(name, naming), None

    base = dict(path=path, expected_head=head,
                expected_upstream=upstream,
                expected_dirty=frozenset(dirty))

    if behind:
        if dirty or ahead:
            return None, Blocked(name, [
                "changed both here and on GitHub; resolve it first, "
                "nothing was overwritten"]), None
        return Action("pull", name,
                      [f"{behind} update(s) on GitHub"], **base), None, None

    if dirty:
        from .gitutil import is_whitespace_only
        if is_whitespace_only(path, dirty):
            note = (f"{name}: only whitespace/line-ending changes; "
                    "left uncommitted (no junk commit)")
            if ahead:
                return Action("push", name,
                              [f"{ahead} commit(s) not pushed yet"],
                              **base), None, note
            return None, None, note
        hits = scan_for_secrets(
            [p for p in path.rglob("*")
             if p.is_file() and ".git" not in p.parts
             and not p.is_symlink()])
        if hits:
            return None, Blocked(name, [
                "refusing to publish possible secret file(s): "
                + ", ".join(sorted(set(hits)))]), None
        detail = _describe_dirty(dirty)
        if ahead:
            detail.append(f"plus {ahead} earlier commit(s) not pushed yet")
        return Action("commit-push", name, detail, **base), None, None

    if ahead:
        hits = scan_unpushed(path)
        if hits:
            return None, Blocked(name, [
                "unpushed commits contain possible secret file(s): "
                + ", ".join(sorted(set(hits)))]), None
        return Action("push", name,
                      [f"{ahead} commit(s) not pushed yet"], **base), None, None

    if upstream is None:
        if commit_count(path) == 0:
            return None, Blocked(name, [
                "no commits and no upstream; clone it again or set "
                "the remote"]), None
        code, _o, _e = run(
            ["git", "config", "--get", "remote.origin.url"], cwd=path)
        if code != 0:
            return None, Blocked(name, [
                "has no remote on GitHub; clone it again or set the "
                "remote"]), None
        if not fetched:
            return None, Blocked(name, [
                "could not reach GitHub (fetch failed), so the real "
                f"state is unknown: {last_line(err)}"]), None
        return Action("push", name,
                      ["commits exist but were never pushed (no upstream)"],
                      **base), None, None

    return None, None, None  # up to date


def scan_root(root, gists, include_new=True, only_name=None):
    """Classify everything. gists=None means GitHub list unavailable."""
    root = Path(root)
    result = Scan()
    gist_ids = {g["id"] for g in gists} if gists is not None else None

    linked = local_gists(root)
    by_id = {}
    for path in linked:
        gid = gist_remote_id(path)
        if gid:
            by_id.setdefault(gid, []).append(path.name)
    duplicates = {gid: names for gid, names in by_id.items()
                  if len(names) > 1}
    present_ids = set(by_id)

    targets = [p for p in linked
               if only_name is None or p.name == only_name]
    with ThreadPoolExecutor(max_workers=MAX_WORKERS) as pool:
        classified = list(pool.map(
            lambda p: (p, _classify_linked(p, gist_ids, duplicates)),
            targets))
    for path, (action, blocked, note) in classified:
        if action:
            result.actions.append(action)
        elif blocked:
            result.blocked.append(blocked)
        elif note:
            result.notes.append(note)
        else:
            result.up_to_date.append(path.name)

    # Interrupted creates: leftover tmp folders are never ignored.
    for entry in sorted(root.iterdir(), key=lambda p: p.name) \
            if root.is_dir() else []:
        if not entry.name.startswith(TMP_PREFIX) or not entry.is_dir():
            continue
        original = entry.name[len(TMP_PREFIX):]
        if not (entry / ".gist-sync-marker").is_file():
            result.blocked.append(Blocked(entry.name, [
                "leftover folder without a gist-sync marker; inspect "
                "and move or delete it yourself, it is never removed "
                "automatically"]))
        elif (root / original).exists():
            result.blocked.append(Blocked(entry.name, [
                f"leftover from an interrupted create, but {original}/ "
                "also exists; compare them and remove the leftover "
                "yourself"]))
        else:
            result.actions.append(Action(
                "restore", original,
                [f"interrupted create left your files in {entry.name}/"],
                path=entry, target_name=original))

    if gists is not None and only_name is None:
        missing = [g for g in gists if g["id"] not in present_ids]
        taken = {p.name.casefold() for p in child_folders(root)}
        unlinked = {p.name: p for p in unlinked_folders(root)}
        for gist in missing:
            wanted = folder_name_for_gist(gist)
            if wanted in unlinked:
                folder = unlinked.pop(wanted)
                inspected = inspect_gist_folder(folder)
                detail = [
                    "folder exists but is not linked to its gist "
                    "(a create or clone was interrupted)"]
                gist_files = set(gist.get("files") or [])
                local_files = {p.name for p in inspected.files}
                if gist_files != local_files:
                    detail.append(
                        "local files differ from GitHub; relinking "
                        "keeps your local files and the difference "
                        "shows up as local changes afterwards")
                result.actions.append(Action(
                    "relink", wanted, detail, path=folder, gist=gist,
                    snapshot=_snapshot(folder)))
                continue
            target = safe_folder_name(gist, taken)
            taken.add(target.casefold())
            detail = ["missing locally"]
            if target != wanted:
                detail.append(
                    f"folder name {wanted!r} is taken or unsafe on "
                    f"this system, using {target!r} instead")
            result.actions.append(Action(
                "clone", target, detail, gist=gist, target_name=target))

    if include_new and only_name is None:
        handled = {a.name for a in result.actions if a.kind == "relink"}
        for path in unlinked_folders(root):
            if path.name in handled:
                continue
            inspected = inspect_gist_folder(path)
            if inspected.valid:
                result.actions.append(Action(
                    "create", path.name,
                    [f"new {inspected.language_label} gist folder, "
                     "not created yet"],
                    path=path, snapshot=_snapshot(path)))
            else:
                result.blocked.append(
                    Blocked(path.name, list(inspected.errors)))
        for path in loose_root_files(root):
            result.blocked.append(Blocked(path.name, [
                "file is directly in the root; move it into its own "
                "folder inside the root"]))

    result.actions.sort(key=lambda a: a.name.casefold())
    result.blocked.sort(key=lambda b: b.name.casefold())
    result.up_to_date.sort(key=str.casefold)
    return result


# ---------------------------------------------------------------- report

def print_report(scan):
    print("Scan report:")
    if scan.up_to_date:
        print(f"  Up to date ({len(scan.up_to_date)}): "
              + ", ".join(scan.up_to_date))
    if scan.actions:
        print(f"  Ready ({len(scan.actions)}):")
        for action in scan.actions:
            print(f"    {action.label()}")
            for line in action.detail:
                print(f"      - {line}")
    if scan.blocked:
        print(f"  Blocked / unknown ({len(scan.blocked)}):")
        for item in scan.blocked:
            print(f"    {item.name}:")
            for reason in item.reasons:
                print(f"      - {reason}")
    for note in scan.notes:
        print(f"  Note: {note}")
    if not (scan.actions or scan.blocked or scan.up_to_date):
        print("  Nothing here yet.")


def print_plan(actions):
    print("Plan (nothing has changed yet):")
    for index, action in enumerate(actions, 1):
        mark = "x" if action.selected else " "
        print(f"  {index}. [{mark}] {action.label()}")
        for line in action.detail:
            print(f"       - {line}")


# ---------------------------------------------------------------- execute

def _recheck(action):
    """True when the world still matches the approved plan."""
    if action.kind == "clone":
        return action.path is None or not action.path.exists()
    if action.kind in ("create", "relink"):
        return (action.path.is_dir()
                and not (action.path / ".git").exists()
                and _snapshot(action.path) == action.snapshot)
    if action.kind == "restore":
        return action.path.is_dir()
    path = action.path
    run(["git", "fetch", "--quiet"], cwd=path)
    dirty, _err = _dirty_lines(path)
    return (
        dirty is not None
        and frozenset(dirty) == action.expected_dirty
        and head_sha(path) == action.expected_head
        and upstream_sha(path) == action.expected_upstream
    )


def _verify(action):
    if action.kind in ("clone", "relink", "create"):
        return (action.path is not None
                and gist_remote_id(action.path) == action.gist["id"]
                if action.gist else action.path.is_dir())
    if action.kind == "restore":
        return (action.path.parent / action.target_name).is_dir()
    path = action.path
    run(["git", "fetch", "--quiet"], cwd=path)
    dirty, _ = _dirty_lines(path)
    if action.kind == "pull":
        return head_sha(path) == upstream_sha(path) and not dirty
    # push / commit-push: nothing left ahead of upstream
    code, out, _ = run(
        ["git", "rev-list", "--count", "@{u}..HEAD"], cwd=path)
    return code == 0 and out.strip() == "0"


def execute_action(action, root, create_hook=None):
    """Run one approved action. Returns True on verified success."""
    root = Path(root)
    kind = action.kind

    if kind == "clone":
        target = root / action.target_name
        action.path = target
        if target.is_symlink() or target.exists():
            fail(f"{action.name}: target appeared since the scan; skipped")
            return False
        code, _o, err = run(
            ["gh", "gist", "clone", action.gist["id"], str(target)])
        if code != 0:
            fail(f"{action.name}: clone failed. {last_line(err)}")
            return False
    elif kind == "restore":
        target = root / action.target_name
        try:
            (action.path / ".gist-sync-marker").unlink(missing_ok=True)
            action.path.rename(target)
        except OSError as exc:
            fail(f"{action.name}: could not restore folder: {exc}")
            return False
        action.path = target
    elif kind == "relink":
        staging = root / f".gist-sync-relink-{action.gist['id'][:8]}"
        if staging.exists():
            shutil.rmtree(staging, ignore_errors=True)
        code, _o, err = run(
            ["gh", "gist", "clone", action.gist["id"], str(staging)])
        if code != 0:
            fail(f"{action.name}: relink clone failed. {last_line(err)}")
            return False
        try:
            shutil.move(str(staging / ".git"), str(action.path / ".git"))
        except OSError as exc:
            fail(f"{action.name}: could not relink: {exc}")
            shutil.rmtree(staging, ignore_errors=True)
            return False
        shutil.rmtree(staging, ignore_errors=True)
    elif kind == "create":
        if create_hook is None:
            fail(f"{action.name}: create is not available here")
            return False
        gist_id = create_hook(action)
        if not gist_id:
            return False
        action.gist = {"id": gist_id}
    elif kind == "pull":
        code, _o, err = run(["git", "pull", "--ff-only"], cwd=action.path)
        if code != 0:
            fail(f"{action.name}: pull failed. {last_line(err)}")
            return False
    elif kind in ("push", "commit-push"):
        if kind == "commit-push":
            code, _o, err = run(["git", "add", "-A"], cwd=action.path)
            if code != 0:
                fail(f"{action.name}: git add failed. {last_line(err)}")
                return False
            code, _o, _e = run(
                ["git", "diff", "--cached", "--quiet"], cwd=action.path)
            if code != 0:
                message = f"auto update: {datetime.now():%Y-%m-%d %H:%M}"
                code, _o, err = run(
                    ["git", "commit", "-m", message], cwd=action.path)
                if code != 0:
                    fail(f"{action.name}: commit failed. {last_line(err)}")
                    if "unable to auto-detect email address" in err:
                        error("git does not know who you are. Run once:")
                        error('  git config --global user.name "Your Name"')
                        error('  git config --global user.email '
                              '"you@example.com"')
                    return False
        if action.expected_upstream:
            code, _o, err = run(["git", "push"], cwd=action.path)
        else:
            code, _o, err = run(
                ["git", "push", "-u", "origin", "HEAD"], cwd=action.path)
        if code != 0:
            fail(f"{action.name}: push failed. {last_line(err)}")
            return False

    if not _verify(action):
        fail(f"{action.name}: ran, but verification did not pass; "
             "check it manually before trusting this result")
        return False
    ok(f"{action.name}: done and verified")
    return True


def execute_plan(actions, root, create_hook=None):
    """Recheck + run + verify each selected action. Returns failures."""
    failures = 0
    for action in actions:
        if not action.selected:
            skip(f"{action.name}: skipped by you")
            continue
        if not _recheck(action):
            fail(f"{action.name}: changed since you approved the plan; "
                 "skipped, run again to get a fresh plan")
            failures += 1
            continue
        if not execute_action(action, root, create_hook):
            failures += 1
    return failures
