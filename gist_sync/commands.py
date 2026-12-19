"""The commands: setup, list, clone, status, sync, create, auto."""

import shutil
from pathlib import Path

from .config import (
    expand_folder,
    prompt_for_folder,
    resolve_root_dir,
    save_config,
    saved_root,
    validate_folder,
)
from .github import (
    check_gh,
    check_git,
    fetch_gists,
    folder_name_for_gist,
    is_standard_gist,
)
from .gitutil import commit_count, is_whitespace_only, last_line, run, sync_counts
from .local import (
    gist_id_for_folder,
    local_gist_map,
    local_gists,
    new_file_errors,
    scan_for_secrets,
    sync_one,
    unlinked_folders,
)
from .model import (
    base_name_from_files,
    child_folders,
    inspect_gist_folder,
    loose_root_files,
)
from .output import error, fail, info, ok, skip
from .ui import (
    ask_description,
    ask_public_or_secret,
    ask_yes_no,
    pick_from_list,
)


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
    if check_gh() and check_git() and ask_yes_no(
        "Fetch all your gists into this root now?", default=True
    ):
        return fetch_all_into_root(root)
    return 0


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
    """List the logged-in user's gists, including secret gists.

    Descriptions are not shown because they may contain Persian,
    which does not render correctly in the terminal.
    """
    if not check_gh():
        return 1
    gists = fetch_gists()
    if gists is None:
        return 1
    if not gists:
        info("No gists found.")
        return 0
    pick_from_list(
        gists,
        _format_gist,
        title=f"Your gists ({len(gists)}):",
        allow_pick=False,
    )
    return 0


def clone_one_gist(gist, root, present=None):
    """Clone one missing gist. Returns 'cloned', 'skipped', or 'failed'."""
    present = present if present is not None else local_gist_map(root)
    if gist["id"] in present:
        skip(f"{present[gist['id']].name}: already exists")
        return "skipped"

    suggested = folder_name_for_gist(gist)
    target = root / suggested
    if target.is_symlink():
        fail(f"{target.name}: refusing to clone into a symlink")
        return "failed"
    if target.exists():
        if gist_id_for_folder(target) == gist["id"]:
            skip(f"{target.name}: already exists")
            return "skipped"
        fail(
            f"{target.name}: folder already exists but is not linked "
            f"to this gist; nothing overwritten"
        )
        return "failed"

    info(f"Cloning {target.name} ({gist['id']}) ...")
    code, _out, err = run(["gh", "gist", "clone", gist["id"], str(target)])
    if code != 0:
        fail(f"{target.name}: clone failed. {last_line(err)}")
        return "failed"
    ok(f"{target.name}: cloned")
    return "cloned"


def fetch_all_into_root(root):
    """Fetch every gist and clone the ones missing from root."""
    gists = fetch_gists()
    if gists is None:
        return 1
    present = local_gist_map(root)
    counts = {"cloned": 0, "skipped": 0, "failed": 0}
    for gist in gists:
        counts[clone_one_gist(gist, root, present)] += 1
        present = local_gist_map(root)
    print(
        f"Done: {counts['cloned']} cloned, "
        f"{counts['skipped']} skipped, {counts['failed']} failed."
    )
    return 1 if counts["failed"] else 0


def cmd_clone(args):
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    return fetch_all_into_root(root)


def _status_for_linked(path):
    code, out, err = run(["git", "status", "--porcelain"], cwd=path)
    if code != 0:
        fail(f"{path.name}: could not check status. {last_line(err)}")
        return False
    changed = [line for line in out.splitlines() if line.strip()]
    ahead, behind = sync_counts(path)
    inspected = inspect_gist_folder(path)
    language = f" [{inspected.language_label}]" if inspected.languages else ""
    naming_errors = new_file_errors(path, changed)
    unpushed_no_upstream = ahead is None and commit_count(path) > 0

    if naming_errors:
        print(f"[INVALID] {path.name}: new file naming needs fixing")
        for message in naming_errors:
            print(f"    {message}")

    if (
        not changed
        and (ahead or 0) == 0
        and (behind or 0) == 0
        and not unpushed_no_upstream
    ):
        print(f"[CLEAN] {path.name}{language}")
    else:
        if changed:
            print(
                f"[CHANGED] {path.name}{language}: "
                f"{len(changed)} file(s)"
            )
            for line in changed[:5]:
                print(f"    {line.strip()}")
            if len(changed) > 5:
                print(f"    ... and {len(changed) - 5} more")
        if ahead is None:
            count = commit_count(path)
            if count > 0:
                print(
                    f"[UNPUSHED] {path.name}: {count} commit(s) "
                    "not pushed yet (no upstream)"
                )
            else:
                print(f"[UNPUSHED] {path.name}: no upstream to compare")
        elif ahead > 0:
            print(f"[UNPUSHED] {path.name}: {ahead} commit(s) not pushed yet")
        if (behind or 0) > 0:
            print(
                f"[BEHIND] {path.name}: {behind} commit(s) on GitHub, "
                "run sync to pull them"
            )
    return not naming_errors


def cmd_status(args):
    if not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")

    folders = child_folders(root)
    loose = loose_root_files(root)
    if not folders and not loose:
        info(f"No gist folders found in {root}.")
        info("Run: python3 gist_sync.py clone")
        return 0

    healthy = True
    linked = {path.resolve() for path in local_gists(root)}
    for path in folders:
        if path.resolve() in linked:
            healthy = _status_for_linked(path) and healthy
            continue
        inspected = inspect_gist_folder(path)
        if inspected.valid:
            print(f"[NEW] {path.name} [{inspected.language_label}]: not created yet")
        else:
            healthy = False
            print(f"[INVALID] {path.name}")
            for message in inspected.errors:
                print(f"    {message}")

    for path in loose:
        healthy = False
        print(
            f"[MISPLACED] {path.name}: move it into its own folder "
            "inside the root"
        )
    return 0 if healthy else 1


def cmd_sync(args):
    if not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")

    counts = {"ok": 0, "skip": 0, "fail": 0}
    for path in local_gists(root):
        counts[sync_one(path)] += 1

    problems = 0
    for path in unlinked_folders(root):
        inspected = inspect_gist_folder(path)
        if inspected.valid:
            info(f"{path.name}: new gist folder, run auto or create to publish it")
        else:
            problems += 1
            fail(f"{path.name}: invalid gist folder")
            for message in inspected.errors:
                error(f"  {message}")
    for path in loose_root_files(root):
        problems += 1
        fail(f"{path.name}: file is directly in the root; move it into its own folder")

    print(
        f"Done: {counts['ok']} synced, "
        f"{counts['skip']} skipped, {counts['fail'] + problems} failed."
    )
    return 1 if counts["fail"] or problems else 0


def _move_back(moved_aside, source_folder):
    try:
        (moved_aside / ".gist-sync-marker").unlink(missing_ok=True)
        moved_aside.rename(source_folder)
    except OSError:
        pass


def create_gist_from_folder(folder, secret, desc, root):
    """Create a gist from one valid unlinked folder inside root.

    The folder is moved aside before anything is created on GitHub,
    then the new gist is cloned back under the same folder name.
    On failure the original folder is restored.
    """
    folder = Path(folder)
    root = Path(root)
    if folder.parent.resolve() != root.resolve():
        error("A new gist folder must be directly inside the root folder.")
        return 1
    if (folder / ".git").exists():
        error(f"{folder.name}: already linked to a gist")
        return 1
    inspected = inspect_gist_folder(folder)
    if not inspected.valid:
        fail(f"{folder.name}: invalid gist folder")
        for message in inspected.errors:
            error(f"  {message}")
        return 1
    hits = scan_for_secrets(inspected.files)
    if hits:
        error(
            "Refusing to publish possible secret file(s): "
            f"{', '.join(hits)}. Remove them first."
        )
        return 1

    moved_aside = root / (".gist-sync-tmp-" + folder.name)
    if moved_aside.exists():
        if (moved_aside / ".gist-sync-marker").is_file():
            shutil.rmtree(moved_aside, ignore_errors=True)
        else:
            error(
                f"Folder {moved_aside.name} already exists and is not "
                "ours; move it away first."
            )
            return 1
    try:
        folder.rename(moved_aside)
        (moved_aside / ".gist-sync-marker").write_text(
            "gist-sync\n", encoding="utf-8"
        )
    except OSError as exc:
        error(f"Could not move the folder aside: {exc}")
        return 1

    files = [moved_aside / path.name for path in inspected.files]
    cmd = [
        "gh", "gist", "create",
        *(
            ("./" + str(path)) if str(path).startswith("-") else str(path)
            for path in files
        ),
    ]
    if not secret:
        cmd.append("--public")
    if desc:
        cmd.extend(["--desc", desc])
    code, out, err = run(cmd)
    if code != 0:
        fail(f"Could not create gist. {last_line(err)}")
        _move_back(moved_aside, folder)
        return 1

    url = out.strip().splitlines()[-1].strip() if out.strip() else ""
    gist_id = url.rstrip("/").split("/")[-1] if url else ""
    ok(f"Created gist: {url or '(no URL returned)'}")
    if not gist_id:
        fail("GitHub did not return a gist id; local folder restored.")
        _move_back(moved_aside, folder)
        return 1

    code, _out, err = run(["gh", "gist", "clone", gist_id, str(folder)])
    if code != 0:
        fail(f"Created on GitHub, but clone failed. {last_line(err)}")
        info("Run: python3 gist_sync.py clone  to fetch it locally.")
        _move_back(moved_aside, folder)
        return 1

    shutil.rmtree(moved_aside, ignore_errors=True)
    ok(f"Cloned locally to: {folder}")
    return 0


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
    return create_gist_from_folder(folder, args.secret, args.desc, root)


def cmd_auto(args):
    """Detect missing, changed, new, and invalid gist folders.

    Missing gists are cloned, linked folders are synced, and valid
    new folders are offered for creation. Invalid folders and loose
    root files are reported clearly and never guessed or renamed.
    """
    if not check_gh() or not check_git():
        return 1
    root = resolve_root_dir(args)
    if root is None:
        return 1
    info(f"Using root: {root}")
    gists = fetch_gists()
    if gists is None:
        return 1

    present = local_gist_map(root)
    missing = [gist for gist in gists if gist["id"] not in present]

    changed = []
    for path in local_gists(root):
        code, out, err = run(["git", "status", "--porcelain"], cwd=path)
        if code != 0:
            fail(f"{path.name}: could not check status. {last_line(err)}")
            continue
        lines = [line for line in out.splitlines() if line.strip()]
        ahead, behind = sync_counts(path)
        if lines or ahead is None or (ahead or 0) > 0 or (behind or 0) > 0:
            changed.append(
                {
                    "path": path,
                    "lines": lines,
                    "ahead": ahead,
                    "behind": behind,
                    "ws_only": bool(lines) and is_whitespace_only(path, lines),
                    "naming_errors": new_file_errors(path, lines),
                }
            )

    new_folders = []
    invalid_folders = []
    missing_names = {folder_name_for_gist(gist) for gist in missing}
    for path in unlinked_folders(root):
        inspected = inspect_gist_folder(path)
        if path.name in missing_names:
            invalid_folders.append(
                (
                    inspected,
                    "folder exists but is not linked to the matching gist",
                )
            )
        elif inspected.valid:
            new_folders.append(inspected)
        else:
            invalid_folders.append((inspected, None))
    loose = loose_root_files(root)

    if not missing and not changed and not new_folders:
        if invalid_folders or loose:
            print("Found problems:")
            for inspected, reason in invalid_folders:
                print(f"  {inspected.name}/: invalid gist folder")
                if reason:
                    print(f"    {reason}")
                for message in inspected.errors:
                    print(f"    {message}")
            for path in loose:
                print(
                    f"  {path.name}: file is directly in the root; "
                    "move it into its own folder"
                )
            return 1
        ok("Everything is up to date.")
        return 0

    print("Found:")
    for gist in missing:
        print(f"  {folder_name_for_gist(gist)}: missing locally, will be cloned")
    for item in changed:
        parts = []
        if item["lines"]:
            names = [line[3:].strip() for line in item["lines"]]
            shown = ", ".join(names[:5])
            if len(names) > 5:
                shown += f", ... and {len(names) - 5} more"
            label = f"{len(names)} file(s) changed: {shown}"
            if item["ws_only"]:
                label += " (line endings/whitespace only)"
            parts.append(label)
        if (item["ahead"] or 0) > 0:
            parts.append(f"{item['ahead']} commit(s) not pushed yet")
        if item["ahead"] is None:
            parts.append("no upstream to compare")
        if (item["behind"] or 0) > 0:
            parts.append(f"{item['behind']} update(s) to pull from GitHub")
        print(f"  {item['path'].name}: {'; '.join(parts)}")
        for message in item["naming_errors"]:
            print(f"    {message}")
    for inspected in new_folders:
        print(
            f"  {inspected.name}/ [{inspected.language_label}]: "
            "new gist folder, not created yet"
        )
    for inspected, reason in invalid_folders:
        print(f"  {inspected.name}/: invalid gist folder, will be skipped")
        if reason:
            print(f"    {reason}")
        for message in inspected.errors:
            print(f"    {message}")
    for path in loose:
        print(
            f"  {path.name}: file is directly in the root; "
            "move it into its own folder"
        )

    failed = len(invalid_folders) + len(loose)
    present = local_gist_map(root)
    for gist in missing:
        if clone_one_gist(gist, root, present) == "failed":
            failed += 1
        present = local_gist_map(root)
    for item in changed:
        if sync_one(item["path"]) == "fail":
            failed += 1
    for inspected in new_folders:
        if not ask_yes_no(
            f"Create a new gist from {inspected.name}/?", default=True
        ):
            skip(f"{inspected.name}: skipped")
            continue
        secret = ask_public_or_secret()
        desc = ask_description()
        if create_gist_from_folder(inspected.path, secret, desc, root) != 0:
            failed += 1

    if failed:
        print(f"Done, with {failed} failure(s).")
        return 1
    ok("Done.")
    return 0
