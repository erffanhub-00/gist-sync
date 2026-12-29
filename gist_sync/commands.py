"""The commands: setup, list, clone, status, sync, create, auto.

Every command that can change something follows the same flow:
scan, show the report and the plan, wait for explicit confirmation
(or --yes), execute with a recheck before each item, and verify
afterwards. --dry-run shows the report and plan and changes
nothing. A lock file stops two runs racing on the same root.
"""

import shutil
import sys
from pathlib import Path

from .config import (
    expand_folder,
    prompt_for_folder,
    resolve_root_dir,
    save_config,
    saved_root,
    validate_folder,
)
from .engine import (
    RootLock,
    execute_plan,
    print_plan,
    print_report,
    scan_root,
)
from .github import (
    check_gh,
    check_git,
    fetch_gists,
    folder_name_for_gist,
    safe_folder_name,
)
from .gitutil import last_line, run
from .local import gist_id_for_folder, local_gist_map, scan_for_secrets
from .model import base_name_from_files, inspect_gist_folder
from .output import error, fail, info, ok, skip
from .ui import (
    ask_description,
    ask_public_or_secret,
    ask_yes_no,
    confirm_plan,
    pick_from_list,
)


def _flags(args):
    return bool(getattr(args, "yes", False)), bool(
        getattr(args, "dry_run", False))


def run_plan(scan, root, args, create_hook=None):
    """Report -> plan -> confirm -> execute. Returns an exit code."""
    yes, dry_run = _flags(args)
    print_report(scan)
    if not scan.actions:
        if scan.blocked:
            print("Nothing safe to run; fix the blocked items above.")
            return 1
        ok("Everything is up to date.")
        return 0
    if dry_run:
        print_plan(scan.actions)
        info("Dry run: nothing was changed.")
        return 1 if scan.blocked else 0
    if yes:
        print_plan(scan.actions)
        info("Running the plan (--yes).")
    elif not confirm_plan(scan.actions, print_plan):
        info("Cancelled. Nothing was changed.")
        return 1 if scan.blocked else 0
    failures = execute_plan(scan.actions, root, create_hook)
    if failures or scan.blocked:
        print(f"Done, with {failures} failure(s)"
              + (f" and {len(scan.blocked)} blocked item(s)."
                 if scan.blocked else "."))
        return 1
    ok("Done. Everything selected is synced and verified.")
    return 0


def _create_hook(args):
    """Ask public/secret + description per new gist, then create it.

    With --yes (automation) the safe defaults are used: secret gist,
    no description. Returns the new gist id or None.
    """
    yes, _ = _flags(args)

    def hook(action):
        if yes:
            secret, desc = True, ""
        else:
            secret = ask_public_or_secret()
            desc = ask_description()
        return create_gist_from_folder(
            action.path, secret, desc, action.path.parent,
            return_id=True)

    return hook


def cmd_setup(args):
    """Choose or change the root folder that holds every gist folder."""
    saved = saved_root()
    if saved:
        info(f"Current gists root: {saved}")
    chosen = (
        getattr(args, "folder", None)
        or getattr(args, "root", None)
        or getattr(args, "base_dir", None)
    )
    root = expand_folder(chosen) if chosen is not None else prompt_for_folder()
    if not validate_folder(root):
        return 1
    if not save_config(root):
        return 1
    ok(f"Gists root set to: {root}")
    info("Each gist will live in its own folder inside that root.")
    yes, _ = _flags(args)
    if check_gh() and check_git() and (
            yes or ask_yes_no(
                "Fetch all your gists into this root now?", default=True)):
        return _with_lock(root, lambda: _clone_flow(args, root))
    return 0


def _with_lock(root, fn):
    with RootLock(root) as lock:
        if lock is None:
            return 1
        return fn()


def _language_label_for_files(files):
    base = base_name_from_files(files)
    if not base:
        return "existing files"
    languages = []
    for language in ("fa", "en"):
        if f"{base}-{language}.md" in files:
            languages.append(language.upper())
    return "+".join(languages)


def _format_gist(gist):
    name = folder_name_for_gist(gist)
    label = _language_label_for_files(gist["files"])
    visibility = ""
    if gist.get("public") is True:
        visibility = ", public"
    elif gist.get("public") is False:
        visibility = ", secret"
    files = f": {', '.join(gist['files'])}" if gist["files"] else ""
    return f"{name} [{label}{visibility}]{files}"


def cmd_list(args):
    """List the logged-in user's gists, including secret gists."""
    if not check_gh():
        return 1
    gists = fetch_gists()
    if gists is None:
        return 1
    if not gists:
        info("No gists found.")
        return 0
    pick_from_list(
        gists, _format_gist,
        title=f"Your gists ({len(gists)}):", allow_pick=False)
    return 0


def clone_one_gist(gist, root, present=None, target_name=None):
    """Clone one missing gist. Returns 'cloned', 'skipped', 'failed'."""
    present = present if present is not None else local_gist_map(root)
    if gist["id"] in present:
        skip(f"{present[gist['id']].name}: already exists")
        return "skipped"
    target = Path(root) / (target_name or safe_folder_name(gist))
    if target.is_symlink():
        fail(f"{target.name}: refusing to clone into a symlink")
        return "failed"
    if target.exists():
        if gist_id_for_folder(target) == gist["id"]:
            skip(f"{target.name}: already exists")
            return "skipped"
        fail(f"{target.name}: folder already exists but is not linked "
             "to this gist; nothing overwritten")
        return "failed"
    info(f"Cloning {target.name} ({gist['id']}) ...")
    code, _out, err = run(["gh", "gist", "clone", gist["id"], str(target)])
    if code != 0:
        fail(f"{target.name}: clone failed. {last_line(err)}")
        return "failed"
    ok(f"{target.name}: cloned")
    return "cloned"


def _clone_flow(args, root):
    gists = fetch_gists()
    if gists is None:
        return 1
    scan = scan_root(root, gists, include_new=False)
    scan.actions = [a for a in scan.actions
                    if a.kind in ("clone", "relink", "restore")]
    return run_plan(scan, root, args)


def cmd_clone(args):
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    return _with_lock(root, lambda: _clone_flow(args, root))


def cmd_status(args):
    """Read-only report. Fetch failures show as blocked/unknown."""
    if not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    gists = fetch_gists() if check_gh() else None
    if gists is None:
        info("GitHub list unavailable: orphan and missing-gist "
             "checks were skipped, local state is shown as-is.")
    scan = scan_root(root, gists)
    print_report(scan)
    return 1 if scan.blocked else 0


def cmd_sync(args):
    """Sync linked folders (all, or one named folder)."""
    if not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    only = getattr(args, "name", None)

    def flow():
        gists = fetch_gists() if check_gh() else None
        scan = scan_root(root, gists, include_new=False, only_name=only)
        if only and not (scan.actions or scan.blocked
                         or scan.up_to_date or scan.notes):
            error(f"No gist folder named {only!r} in the root.")
            return 1
        return run_plan(scan, root, args)

    return _with_lock(root, flow)


def _move_back(moved_aside, source_folder):
    try:
        (moved_aside / ".gist-sync-marker").unlink(missing_ok=True)
        moved_aside.rename(source_folder)
    except OSError:
        pass


def create_gist_from_folder(folder, secret, desc, root, return_id=False):
    """Create a gist from one valid unlinked folder inside root.

    The folder is moved aside before anything is created on GitHub,
    then the new gist is cloned back under the same folder name.
    On failure the original folder is restored; if the gist was
    created but the clone failed, the next scan offers a relink
    instead of leaving the folder stuck.
    """
    folder = Path(folder)
    root = Path(root)

    def done(code, gist_id=None):
        return gist_id if return_id else code

    if folder.parent.resolve() != root.resolve():
        error("A new gist folder must be directly inside the root folder.")
        return done(1)
    if (folder / ".git").exists():
        error(f"{folder.name}: already linked to a gist")
        return done(1)
    inspected = inspect_gist_folder(folder)
    if not inspected.valid:
        fail(f"{folder.name}: invalid gist folder")
        for message in inspected.errors:
            error(f"  {message}")
        return done(1)
    hits = scan_for_secrets(inspected.files)
    if hits:
        error("Refusing to publish possible secret file(s): "
              f"{', '.join(hits)}. Remove them first.")
        return done(1)

    moved_aside = root / (".gist-sync-tmp-" + folder.name)
    if moved_aside.exists():
        if (moved_aside / ".gist-sync-marker").is_file() \
                and not folder.exists():
            error(f"{moved_aside.name} is left over from an interrupted "
                  "create; run auto to restore it first.")
            return done(1)
        error(f"Folder {moved_aside.name} already exists; "
              "move it away first.")
        return done(1)
    try:
        folder.rename(moved_aside)
        (moved_aside / ".gist-sync-marker").write_text(
            "gist-sync\n", encoding="utf-8")
    except OSError as exc:
        error(f"Could not move the folder aside: {exc}")
        return done(1)

    files = [moved_aside / path.name for path in inspected.files]
    cmd = ["gh", "gist", "create",
           *(("./" + str(p)) if str(p).startswith("-") else str(p)
             for p in files)]
    if not secret:
        cmd.append("--public")
    if desc:
        cmd.extend(["--desc", desc])
    code, out, err = run(cmd)
    if code != 0:
        fail(f"Could not create gist. {last_line(err)}")
        _move_back(moved_aside, folder)
        return done(1)

    url = out.strip().splitlines()[-1].strip() if out.strip() else ""
    gist_id = url.rstrip("/").split("/")[-1] if url else ""
    ok(f"Created gist: {url or '(no URL returned)'}")
    if not gist_id:
        fail("GitHub did not return a gist id; local folder restored.")
        _move_back(moved_aside, folder)
        return done(1)

    code, _out, err = run(["gh", "gist", "clone", gist_id, str(folder)])
    if code != 0:
        fail(f"Created on GitHub, but clone failed. {last_line(err)}")
        info("Your files are restored locally; run auto and choose "
             "the relink action to connect this folder to its gist.")
        _move_back(moved_aside, folder)
        return done(1, gist_id if return_id else None)

    shutil.rmtree(moved_aside, ignore_errors=True)
    ok(f"Cloned locally to: {folder}")
    return done(0, gist_id)


def _resolve_create_folder(value, root):
    candidate = Path(value).expanduser()
    if candidate.exists():
        return candidate.resolve()
    return (root / value).resolve()


def cmd_create(args):
    root = resolve_root_dir(args)
    if root is None:
        return 1
    folder = _resolve_create_folder(args.folder, root)
    if not folder.is_dir():
        error(f"Folder not found: {args.folder}")
        error(f"Create it inside the root first: {root}")
        return 1
    if not check_gh() or not check_git():
        return 1
    info(f"Using root: {root}")
    inspected = inspect_gist_folder(folder)
    if not inspected.valid:
        fail(f"{folder.name}: invalid gist folder")
        for message in inspected.errors:
            error(f"  {message}")
        return 1
    yes, dry_run = _flags(args)
    if dry_run:
        info(f"Dry run: would create a gist from {folder.name}/. "
             "Nothing was changed.")
        return 0
    if not yes and not ask_yes_no(
            f"Create a new {'secret' if args.secret else 'public'} "
            f"gist from {folder.name}/?", default=True):
        info("Cancelled. Nothing was changed.")
        return 0

    def flow():
        result = create_gist_from_folder(
            folder, args.secret, args.desc, root)
        return result

    return _with_lock(root, flow)


def cmd_auto(args):
    """Full scan: missing, changed, new, blocked. Confirm, then run."""
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")

    def flow():
        gists = fetch_gists()
        if gists is None:
            return 1
        scan = scan_root(root, gists)
        return run_plan(scan, root, args, _create_hook(args))

    return _with_lock(root, flow)
