"""The gist folders on this machine, and syncing one of them."""

import re
from datetime import datetime
from pathlib import Path

from .gitutil import (
    commit_count,
    has_remote,
    is_whitespace_only,
    last_line,
    run,
    sync_counts,
)
from .model import child_folders, inspect_gist_folder, language_of_file
from .output import error, fail, ok, skip

_GIST_REMOTE_RE = re.compile(
    r"gist\.github\.com[:/](?:[^/\s]+/)?([0-9a-f]{32})(?:\.git)?\s*$"
)
_SECRET_NAME_RE = re.compile(
    r"(^\.env(\.|$)|\.pem$|\.key$|^id_rsa|^id_ed25519|\.p12$|"
    r"^credentials.*\.json$|secret)",
    re.IGNORECASE,
)
_SECRET_CONTENT_RE = re.compile(
    r"(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|"
    r"AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|"
    r"xox[baprs]-[A-Za-z0-9-]{10,})"
)


def _is_git_folder(path):
    return (path / ".git").is_dir() and not (path / ".git").is_symlink()


def scan_for_secrets(paths):
    """Return suspicious file names by name or obvious secret content."""
    hits = []
    for path in paths:
        path = Path(path)
        if _SECRET_NAME_RE.search(path.name):
            hits.append(path.name)
            continue
        try:
            data = path.read_bytes()[:1_000_000]
        except OSError:
            continue
        if _SECRET_CONTENT_RE.search(data.decode("utf-8", "ignore")):
            hits.append(path.name)
    return hits


def local_gists(base):
    """Direct child folders that are linked gist clones, sorted by name."""
    return [path for path in child_folders(base) if _is_git_folder(path)]


def unlinked_folders(base):
    """Direct child folders that are not linked to a gist yet."""
    return [path for path in child_folders(base) if not _is_git_folder(path)]


def gist_remote_id(path):
    """Gist id from origin, or None if this is not a gist clone."""
    code, out, _err = run(
        ["git", "config", "--get", "remote.origin.url"], cwd=path
    )
    if code != 0:
        return None
    match = _GIST_REMOTE_RE.search(out.strip())
    return match.group(1) if match else None


def gist_id_for_folder(path):
    """Compatibility name for gist_remote_id()."""
    return gist_remote_id(path)


def local_gist_map(base):
    """Map gist id -> local folder, from each folder's git remote.

    A linked gist is recognised by its remote, not only by its
    folder name. That keeps existing clones working and prevents
    clone/auto from making a duplicate under another name.
    """
    mapping = {}
    for path in local_gists(base):
        gist_id = gist_id_for_folder(path)
        if gist_id:
            mapping[gist_id] = path
    return mapping


def new_file_errors(path, status_lines):
    """Errors for newly added files that break the naming model.

    Files already tracked by git are left alone, so an older gist
    already on GitHub can still sync. A new language file, however,
    must use the correct standard name for its folder.
    """
    errors = []
    for line in status_lines:
        if not line.startswith("?? "):
            continue
        name = line[3:].strip().strip('"')
        if name.endswith("/"):
            errors.append(f"unexpected subfolder: {name}")
        elif language_of_file(path.name, name) is None:
            errors.append(
                f"{name} should be named {path.name}-fa.md "
                f"or {path.name}-en.md"
            )
    return errors


def sync_one(path):
    """Sync one linked gist folder. Returns 'ok', 'skip' or 'fail'.

    Website edits are pulled first when that is a clean
    fast-forward. Local changes are committed and pushed. A failed
    push leaves the commit unpushed for the next run. Changes on
    both sides are reported and left for the user to resolve.
    """
    path = Path(path)
    name = path.name
    if path.is_symlink() or gist_remote_id(path) is None:
        skip(f"{name}: not a gist clone, skipped")
        return "skip"
    code, out, err = run(["git", "status", "--porcelain"], cwd=path)
    if code != 0:
        fail(f"{name}: could not check status. {last_line(err)}")
        return "fail"
    changed = [line for line in out.splitlines() if line.strip()]
    ahead, behind = sync_counts(path)
    if ahead is None and not has_remote(path):
        fail(f"{name}: has no remote on GitHub (no upstream). "
             f"Clone it again, or set the remote, then run again.")
        return "fail"
    if (behind or 0) > 0:
        if changed or (ahead or 0) > 0:
            fail(f"{name}: changed both here and on GitHub. "
                 f"Resolve it first, then run again.")
            return "fail"
        code, _out, err = run(["git", "pull", "--ff-only"], cwd=path)
        if code != 0:
            fail(f"{name}: could not pull updates from GitHub. {last_line(err)}")
            return "fail"
        ok(f"{name}: pulled {behind} update(s) from GitHub")
        return "ok"

    naming_errors = new_file_errors(path, changed)
    if naming_errors:
        for message in naming_errors:
            fail(f"{name}: {message}")
        return "fail"

    if not changed and (ahead or 0) == 0 and commit_count(path) == 0:
        skip(f"{name}: no changes")
        return "skip"

    committed = False
    if changed:
        files = [
            item for item in path.iterdir()
            if item.is_file() and not item.is_symlink()
        ]
        hits = scan_for_secrets(files)
        if hits:
            fail(
                f"{name}: refusing to sync possible secret file(s): "
                f"{', '.join(hits)}. Remove them first."
            )
            return "fail"
        code, _out, err = run(["git", "add", "-A"], cwd=path)
        if code != 0:
            fail(f"{name}: git add failed. {last_line(err)}")
            return "fail"
        code, _out, err = run(["git", "diff", "--cached", "--quiet"], cwd=path)
        if code != 0:
            message = f"auto update: {datetime.now():%Y-%m-%d %H:%M}"
            code, _out, err = run(["git", "commit", "-m", message], cwd=path)
            if code != 0:
                fail(f"{name}: git commit failed. {last_line(err)}")
                if "unable to auto-detect email address" in err:
                    error("git does not know who you are. Run once:")
                    error('  git config --global user.name "Your Name"')
                    error('  git config --global user.email "you@example.com"')
                    error("Use the email on your GitHub account, "
                          "or your GitHub noreply address, then run again.")
                return "fail"
            committed = True

    if not committed and ahead == 0:
        skip(f"{name}: no changes")
        return "skip"
    if ahead is None:
        code, _out, err = run(["git", "push", "-u", "origin", "HEAD"], cwd=path)
    else:
        code, _out, err = run(["git", "push"], cwd=path)
    if code != 0:
        fail(f"{name}: git push failed. {last_line(err)}")
        return "fail"
    ok(f"{name}: pushed")
    return "ok"


__all__ = [
    "gist_id_for_folder",
    "gist_remote_id",
    "inspect_gist_folder",
    "is_whitespace_only",
    "local_gist_map",
    "local_gists",
    "new_file_errors",
    "scan_for_secrets",
    "sync_one",
    "unlinked_folders",
]


def scan_unpushed(path):
    """Possible secrets inside commits that have not been pushed yet.

    Checks the file names in the unpushed range and scans the diff
    text for obvious secret patterns, so a secret committed earlier
    cannot slip out on a later push-only run.
    """
    code, out, _ = run(
        ["git", "diff", "--name-only", "@{u}..HEAD"], cwd=path)
    if code != 0:
        code, out, _ = run(
            ["git", "diff", "--name-only",
             "4b825dc642cb6eb9a060e54bf8d69288fbee4904", "HEAD"], cwd=path)
    hits = [name for name in out.splitlines()
            if name.strip() and _SECRET_NAME_RE.search(Path(name).name)]
    code, diff, _ = run(["git", "log", "-p", "@{u}..HEAD"], cwd=path)
    if code != 0:
        code, diff, _ = run(["git", "log", "-p", "HEAD"], cwd=path)
    if code == 0 and _SECRET_CONTENT_RE.search(diff[:2_000_000]):
        hits.append("unpushed commit content")
    return hits
