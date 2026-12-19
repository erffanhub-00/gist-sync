"""The root folder: chosen once with `setup`, then remembered.

The choice is saved in ~/.config/gist-sync/config.json. Only the
folder path is stored, nothing secret. `--root` overrides it for a
single run; `--base-dir` remains as a compatibility alias.
"""

import json
import os
import sys
from pathlib import Path

from .output import error, info

DEFAULT_ROOT = Path.home() / "gists"
CONFIG_PATH = Path.home() / ".config" / "gist-sync" / "config.json"


def expand_folder(text):
    """Expand ~ and environment variables, return an absolute Path."""
    return Path(os.path.expandvars(str(text).strip())).expanduser().resolve()


def load_config():
    """Saved settings, or {} when missing or unreadable."""
    try:
        data = json.loads(CONFIG_PATH.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return {}
    except (OSError, json.JSONDecodeError):
        error(f"Could not read saved settings in {CONFIG_PATH}. Ignoring it.")
        error("Run: python3 gist_sync.py setup  to choose the root again.")
        return {}
    return data if isinstance(data, dict) else {}


def saved_root():
    config = load_config()
    return config.get("root_dir") or config.get("base_dir")


def save_config(root):
    """Save the chosen root. Returns True on success."""
    try:
        CONFIG_PATH.parent.mkdir(parents=True, exist_ok=True)
        CONFIG_PATH.write_text(
            json.dumps(
                {"root_dir": str(root), "base_dir": str(root)}, indent=2
            ) + "\n",
            encoding="utf-8",
        )
    except OSError as exc:
        error(f"Could not save settings to {CONFIG_PATH}: {exc}")
        return False
    return True


def validate_folder(root):
    """Return True when root can be used as the gists root folder."""
    if root.exists() and not root.is_dir():
        error(f"That path is a file, not a folder: {root}")
        return False
    try:
        root.mkdir(parents=True, exist_ok=True)
    except OSError as exc:
        error(f"Could not create folder {root}: {exc}")
        return False
    return True


def prompt_for_folder():
    """Ask for the root folder. Enter accepts ~/gists."""
    if not sys.stdin.isatty():
        return DEFAULT_ROOT
    print("Choose one root folder. Each gist will live in its own folder inside it.")
    try:
        answer = input(f"Root folder for your gists? [{DEFAULT_ROOT}] ").strip()
    except EOFError:
        return DEFAULT_ROOT
    return expand_folder(answer) if answer else DEFAULT_ROOT


def resolve_root_dir(args):
    """Resolve --root/--base-dir, then saved root, then ask once."""
    override = getattr(args, "root", None) or getattr(args, "base_dir", None)
    if override is not None:
        root = expand_folder(override)
        return root if validate_folder(root) else None

    had_config_file = CONFIG_PATH.exists()
    saved = saved_root()
    if saved:
        root = expand_folder(saved)
        return root if validate_folder(root) else None

    root = prompt_for_folder()
    if not validate_folder(root):
        return None
    if not had_config_file and save_config(root):
        info(f"Saved your gists root: {root}")
    return root


# Compatibility for older internal callers.
resolve_base_dir = resolve_root_dir
DEFAULT_BASE = DEFAULT_ROOT
