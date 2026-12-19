"""The arrow-key menu: what runs when the program starts with no command."""

import shutil
import sys

from gist_sync import __version__

from .commands import (
    cmd_auto,
    cmd_clone,
    cmd_list,
    cmd_setup,
    cmd_status,
    cmd_sync,
    create_gist_from_folder,
)
from .config import resolve_root_dir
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
    inspected = [inspect_gist_folder(path) for path in unlinked_folders(root)]
    valid = [item for item in inspected if item.valid]
    invalid = [item for item in inspected if not item.valid]

    for item in invalid:
        fail(f"{item.name}/: invalid gist folder")
        for message in item.errors:
            error(f"  {message}")

    if not valid:
        info("No new gist folder is ready in the root.")
        info("Create a folder such as useful-links/ containing")
        info("useful-links-fa.md and/or useful-links-en.md, then try again.")
        return

    chosen = pick_from_list(
        valid,
        lambda item: f"{item.name}/ [{item.language_label}]",
        title="Create a new gist from a folder:",
        allow_pick=True,
    )
    if chosen is None:
        return
    folder = valid[chosen].path
    secret = ask_public_or_secret()
    desc = ask_description()
    create_gist_from_folder(folder, secret, desc, root)


def _remove_local_folder(root, gist):
    """Remove a deleted gist's local folder only when it is that gist's."""
    candidates = []
    folder = local_gist_map(root).get(gist["id"])
    if folder is not None:
        candidates.append(folder)
    candidates.append(root / folder_name_for_gist(gist))
    candidates.append(root / gist["id"])

    seen = set()
    for candidate in candidates:
        if candidate in seen or not candidate.is_dir() or candidate.is_symlink():
            continue
        seen.add(candidate)
        if gist_remote_id(candidate) != gist["id"]:
            continue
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
        gists,
        lambda gist: folder_name_for_gist(gist),
        title="Delete a gist (fresh list from GitHub):",
        allow_pick=True,
    )
    if chosen is None:
        return
    gist = gists[chosen]
    name = folder_name_for_gist(gist)
    print(f"  {name}")
    print(f"  https://gist.github.com/{gist['id']}")
    if not ask_yes_no("Delete this gist from GitHub?", default=False):
        info("Nothing deleted.")
        return
    code, _out, err = run(["gh", "gist", "delete", gist["id"], "--yes"])
    if code != 0:
        fail(f"Could not delete the gist. {last_line(err)}")
        return
    ok(f"Deleted gist: {name}")
    if not _remove_local_folder(root, gist):
        info("No local folder to remove.")


def cmd_menu(args):
    """Menu mode: every command, with Back (0) where a choice is needed."""
    if not sys.stdin.isatty():
        error(
            "Menu mode needs a terminal. Run it in a terminal, "
            "or use auto mode instead: python3 gist_sync.py auto"
        )
        return 1
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    options = [
        ("1", "Auto sync"),
        ("2", "Create new gist"),
        ("3", "Delete a gist"),
        ("4", "List all gists"),
        ("5", "Clone all gists"),
        ("6", "Status"),
        ("7", "Sync all"),
        ("8", "About Me"),
        ("9", "Change root folder"),
        ("0", "Exit"),
    ]
    while True:
        choice = choose_option(options, f"=== gist-sync {__version__} ===")
        if choice is None or choice == "0":
            return 0
        if choice == "1":
            cmd_auto(args)
        elif choice == "2":
            menu_create(args, root)
        elif choice == "3":
            menu_delete(args, root)
        elif choice == "4":
            cmd_list(args)
        elif choice == "5":
            cmd_clone(args)
        elif choice == "6":
            cmd_status(args)
        elif choice == "7":
            cmd_sync(args)
        elif choice == "8":
            menu_about()
        elif choice == "9":
            cmd_setup(args)
            new_root = resolve_root_dir(args)
            if new_root is not None:
                root = new_root
                info(f"Using root: {root}")
        wait_for_enter()
