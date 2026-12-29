"""The arrow-key menu: opens with the scan report already shown."""

import shutil
import sys
from pathlib import Path

from gist_sync import __version__

from .commands import (
    _create_hook,
    _with_lock,
    cmd_auto,
    cmd_list,
    cmd_setup,
    cmd_sync,
    create_gist_from_folder,
    run_plan,
)
from .config import resolve_root_dir
from .engine import print_report, scan_root
from .github import check_gh, check_git, fetch_gists, folder_name_for_gist
from .gitutil import last_line, run
from .local import gist_remote_id, local_gist_map, unlinked_folders
from .model import inspect_gist_folder
from .output import error, fail, info, ok
from .ui import (
    ask_description,
    ask_public_or_secret,
    ask_yes_no,
    choose_option,
    pick_from_list,
    wait_for_enter,
)


def menu_about():
    print("About Me")
    print("  Erffan_hub")
    print("  Telegram: https://t.me/erffan_hub")
    print("  X: https://x.com/Erffanhub_00")
    print("  GitHub: https://github.com/erffanhub-00")
    print("  Gist: https://gist.github.com/erffanhub-00")


def menu_create(args, root):
    """Create a gist from a valid new folder inside the root."""
    inspected = [inspect_gist_folder(p) for p in unlinked_folders(root)]
    valid = [i for i in inspected if i.valid]
    for item in inspected:
        if not item.valid:
            fail(f"{item.name}/: invalid gist folder")
            for message in item.errors:
                error(f"  {message}")
    if not valid:
        info("No new gist folder is ready in the root.")
        info("Create a folder such as useful-links/ containing")
        info("useful-links-fa.md and/or useful-links-en.md, then try again.")
        return
    chosen = pick_from_list(
        valid, lambda i: f"{i.name}/ [{i.language_label}]",
        title="Create a new gist from a folder:", allow_pick=True)
    if chosen is None:
        return
    folder = valid[chosen].path
    if not ask_yes_no(f"Create a new gist from {folder.name}/?",
                      default=True):
        info("Cancelled. Nothing was changed.")
        return
    secret = ask_public_or_secret()
    desc = ask_description()
    _with_lock(root, lambda: create_gist_from_folder(
        folder, secret, desc, root))


def menu_sync_one(args, root):
    """Pick one gist folder and sync only that one (with a plan)."""
    gists = fetch_gists()
    if gists is None:
        return
    scan = scan_root(root, gists, include_new=False)
    names = sorted(
        {a.name for a in scan.actions}
        | {b.name for b in scan.blocked}
        | set(scan.up_to_date), key=str.casefold)
    if not names:
        info("No gist folders here yet.")
        return
    chosen = pick_from_list(
        names, lambda n: n, title="Sync one gist:", allow_pick=True)
    if chosen is None:
        return
    name = names[chosen]
    scan.actions = [a for a in scan.actions if a.name == name]
    scan.blocked = [b for b in scan.blocked if b.name == name]
    scan.up_to_date = [n for n in scan.up_to_date if n == name]
    _with_lock(root, lambda: run_plan(scan, root, args,
                                      _create_hook(args)))


def _local_state(folder):
    """(dirty lines, ahead count) for delete protection."""
    code, out, _ = run(["git", "status", "--porcelain"], cwd=folder)
    dirty = [l for l in out.splitlines() if l.strip()] if code == 0 else []
    run(["git", "fetch", "--quiet"], cwd=folder)
    code, out, _ = run(
        ["git", "rev-list", "--count", "@{u}..HEAD"], cwd=folder)
    ahead = int(out.strip()) if code == 0 and out.strip().isdigit() else 0
    return dirty, ahead


def _remove_local_folder(root, gist, force=False):
    """Remove a deleted gist's local folder only when it is that gist's.

    A folder with uncommitted or unpushed changes is never removed
    unless force=True, which the caller sets only after an explicit
    extra confirmation showing that state.
    """
    candidates = []
    folder = local_gist_map(root).get(gist["id"])
    if folder is not None:
        candidates.append(folder)
    candidates.append(Path(root) / folder_name_for_gist(gist))
    candidates.append(Path(root) / gist["id"])

    seen = set()
    for candidate in candidates:
        if candidate in seen or not candidate.is_dir() \
                or candidate.is_symlink():
            continue
        seen.add(candidate)
        if gist_remote_id(candidate) != gist["id"]:
            continue
        dirty, ahead = _local_state(candidate)
        if (dirty or ahead) and not force:
            error(f"{candidate.name}: local folder has "
                  f"{len(dirty)} uncommitted change(s) and {ahead} "
                  "unpushed commit(s); not removed.")
            return False
        shutil.rmtree(candidate, ignore_errors=True)
        if candidate.exists():
            error(f"Could not remove the local folder: {candidate.name}")
            return False
        ok(f"Removed the local folder: {candidate.name}")
        return True
    return False


def menu_delete(args, root):
    """Delete a gist picked from the freshest list from GitHub."""
    gists = fetch_gists()
    if gists is None:
        return
    if not gists:
        info("No gists found on GitHub.")
        return
    chosen = pick_from_list(
        gists, lambda g: folder_name_for_gist(g),
        title="Delete a gist (fresh list from GitHub):", allow_pick=True)
    if chosen is None:
        return
    gist = gists[chosen]
    name = folder_name_for_gist(gist)
    print(f"  {name}")
    print(f"  https://gist.github.com/{gist['id']}")

    local = local_gist_map(root).get(gist["id"])
    force = False
    if local is not None:
        dirty, ahead = _local_state(local)
        if dirty or ahead:
            print(f"  Local folder {local.name}/ has {len(dirty)} "
                  f"uncommitted change(s) and {ahead} unpushed "
                  "commit(s) that exist nowhere else.")
            if not ask_yes_no(
                    "Delete the gist AND this local folder anyway?",
                    default=False):
                info("Nothing deleted.")
                return
            force = True
    if not force and not ask_yes_no(
            "Delete this gist from GitHub?", default=False):
        info("Nothing deleted.")
        return
    code, _out, err = run(["gh", "gist", "delete", gist["id"], "--yes"])
    if code != 0:
        fail(f"Could not delete the gist. {last_line(err)}")
        return
    ok(f"Deleted gist: {name}")
    if not _remove_local_folder(root, gist, force=force):
        info("Local folder kept (see above) or none existed.")


def _startup_report(root):
    gists = fetch_gists()
    if gists is None:
        info("Could not list your gists; the menu still works, "
             "sync will retry.")
        return
    print_report(scan_root(root, gists))


def cmd_menu(args):
    """Menu mode: scan report first, then a small managed menu."""
    if not sys.stdin.isatty():
        error("Menu mode needs a terminal. Run it in a terminal, "
              "or use auto mode instead: python3 gist_sync.py auto")
        return 1
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    _startup_report(root)
    options = [
        ("1", "Sync (scan, plan, confirm)"),
        ("2", "Sync one gist"),
        ("3", "Create new gist"),
        ("4", "Delete a gist"),
        ("5", "List all gists"),
        ("6", "Refresh report"),
        ("7", "Change root folder"),
        ("8", "About Me"),
        ("0", "Exit"),
    ]
    while True:
        choice = choose_option(options, f"=== gist-sync {__version__} ===")
        if choice is None or choice == "0":
            return 0
        if choice == "1":
            cmd_auto(args)
        elif choice == "2":
            menu_sync_one(args, root)
        elif choice == "3":
            menu_create(args, root)
        elif choice == "4":
            menu_delete(args, root)
        elif choice == "5":
            cmd_list(args)
        elif choice == "6":
            _startup_report(root)
        elif choice == "7":
            cmd_setup(args)
            new_root = resolve_root_dir(args)
            if new_root is not None:
                root = new_root
                info(f"Using root: {root}")
                _startup_report(root)
        elif choice == "8":
            menu_about()
        wait_for_enter()
