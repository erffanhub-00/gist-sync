"""Argument parsing and the entry point.

Model:
  - Choose one root folder with `setup`.
  - Each direct child folder is one gist, including single-file gists.
  - The folder name is the shared base name. Language files are
    `<folder>-fa.md` and/or `<folder>-en.md`.
  - Adding the other language file to the same folder makes the
    same gist bilingual.

Usage:
    python3 gist_sync.py
    python3 gist_sync.py auto
    python3 gist_sync.py setup [root]
    python3 gist_sync.py list
    python3 gist_sync.py clone
    python3 gist_sync.py status
    python3 gist_sync.py sync
    python3 gist_sync.py create useful-links --desc "Useful links" [--secret]

All terminal output is English. No token is stored; the program
uses your existing `gh` login. Standard library only.
"""

import argparse
import sys
from pathlib import Path

from gist_sync import __version__

from .commands import (
    cmd_auto,
    cmd_clone,
    cmd_create,
    cmd_list,
    cmd_setup,
    cmd_status,
    cmd_sync,
)
from .menu import cmd_menu
from .output import error


def _add_root_arguments(parser, suppress=False):
    default = argparse.SUPPRESS if suppress else None
    parser.add_argument(
        "--root",
        type=Path,
        default=default,
        help="Root folder holding every gist folder, for this run only.",
    )
    parser.add_argument(
        "--base-dir",
        type=Path,
        default=default,
        help="Compatibility alias for --root.",
    )


def build_parser():
    parser = argparse.ArgumentParser(
        prog="gist_sync.py",
        description=(
            "Manage your GitHub Gists from one root folder. "
            "Run with no command to open the menu."
        ),
    )
    parser.add_argument(
        "--version", action="version", version=f"%(prog)s {__version__}"
    )
    _add_root_arguments(parser)
    parser.add_argument(
        "--debug",
        action="store_true",
        help="Show the full error traceback on unexpected errors.",
    )

    common = argparse.ArgumentParser(add_help=False)
    _add_root_arguments(common, suppress=True)
    common.add_argument(
        "--yes", action="store_true", default=argparse.SUPPRESS,
        help="Run the shown plan without asking (for automation).")
    common.add_argument(
        "--dry-run", action="store_true", default=argparse.SUPPRESS,
        help="Show the report and plan, change nothing.")
    parser.add_argument(
        "--yes", action="store_true",
        help="Run the shown plan without asking (for automation).")
    parser.add_argument(
        "--dry-run", action="store_true",
        help="Show the report and plan, change nothing.")
    sub = parser.add_subparsers(dest="command", metavar="command")

    p_setup = sub.add_parser(
        "setup",
        parents=[common],
        help="Choose the root folder that holds every gist folder.",
    )
    p_setup.add_argument(
        "folder",
        nargs="?",
        type=Path,
        default=None,
        help="Root folder to use. If omitted, you will be asked.",
    )
    p_setup.set_defaults(func=cmd_setup)

    p_list = sub.add_parser(
        "list", parents=[common], help="List all your gists on GitHub."
    )
    p_list.set_defaults(func=cmd_list)

    p_clone = sub.add_parser(
        "clone",
        parents=[common],
        help="Clone all your gists into the root folder.",
    )
    p_clone.set_defaults(func=cmd_clone)

    p_status = sub.add_parser(
        "status",
        parents=[common],
        help="Show local gist folders, languages, changes, and problems.",
    )
    p_status.set_defaults(func=cmd_status)

    p_sync = sub.add_parser(
        "sync",
        parents=[common],
        help="Scan, show a plan, and sync after your confirmation.",
    )
    p_sync.add_argument(
        "name", nargs="?", default=None,
        help="Sync only this gist folder (default: all).")
    p_sync.set_defaults(func=cmd_sync)

    p_create = sub.add_parser(
        "create",
        parents=[common],
        help="Create a gist from a valid folder inside the root.",
    )
    p_create.add_argument(
        "folder",
        help="Gist folder name inside the root, or its full path.",
    )
    p_create.add_argument("--desc", default="", help="Description for the gist.")
    p_create.add_argument(
        "--secret",
        action="store_true",
        help="Create a secret (unlisted) gist. Default is public.",
    )
    p_create.set_defaults(func=cmd_create)

    p_menu = sub.add_parser(
        "menu", parents=[common], help="Open the arrow-key menu."
    )
    p_menu.set_defaults(func=cmd_menu)

    p_auto = sub.add_parser(
        "auto",
        parents=[common],
        help="Full scan and plan: missing, changed, new, blocked.",
    )
    p_auto.set_defaults(func=cmd_auto)
    return parser


def main(argv=None):
    parser = build_parser()
    args = parser.parse_args(argv)
    if not getattr(args, "func", None):
        args.func = cmd_menu
    try:
        return args.func(args)
    except KeyboardInterrupt:
        print("\nCancelled.")
        return 130
    except Exception as exc:
        if args.debug:
            raise
        error(f"Unexpected error: {exc}")
        error("Run again with --debug to see the full error.")
        return 1


if __name__ == "__main__":
    sys.exit(main())
