"""Talking to GitHub through the `gh` CLI. No token is stored here."""

import json
import os
import shutil
from pathlib import Path

from .gitutil import last_line, run
from .model import base_name_from_files
from .output import error

GISTS_PER_PAGE = 100


def check_gh():
    """Return True when gh is installed and logged in, else print why."""
    if shutil.which("gh") is None:
        error("gh is not installed.")
        error("Install it with your system package manager, then run:")
        error("  gh auth login")
        return False
    code, _out, err = run(["gh", "auth", "status"])
    if code != 0:
        error("Not logged in to GitHub.")
        error("Run: gh auth login")
        if err.strip():
            error(last_line(err))
        return False
    return True


def check_git():
    if shutil.which("git") is None:
        error("git is not installed.")
        error("Install it with your system package manager.")
        return False
    return True


def _parse_gist_items(data):
    """Turn one page of API/list JSON into gist dicts, or None."""
    if not isinstance(data, list):
        error("GitHub returned an unexpected response.")
        return None
    gists = []
    for item in data:
        if not isinstance(item, dict) or "id" not in item:
            continue
        raw_files = item.get("files")
        if isinstance(raw_files, dict):
            names = sorted(raw_files.keys())
        elif isinstance(raw_files, list):
            names = sorted(
                str(entry.get("filename", ""))
                for entry in raw_files
                if isinstance(entry, dict) and entry.get("filename")
            )
        else:
            names = []
        gists.append(
            {
                "id": str(item["id"]),
                "description": str(item.get("description") or ""),
                "files": names,
                "public": item.get("public"),
            }
        )
    return gists


def _parse_page(out):
    try:
        data = json.loads(out)
    except json.JSONDecodeError:
        error("GitHub returned a response this program could not read.")
        return None
    return _parse_gist_items(data)


def fetch_gists():
    """Return the logged-in user's gists, including secret gists.

    The authenticated `gists` endpoint is used instead of a public
    user endpoint, so secret gists are listed, cloned, and deleted
    by the same flows as public gists. Pages are walked until a
    short page is returned.
    """
    gists = []
    page = 1
    while True:
        code, out, err = run(
            ["gh", "api", f"gists?per_page={GISTS_PER_PAGE}&page={page}"]
        )
        if code != 0:
            if page > 1:
                error("Could not fetch your gists from GitHub.")
                if err.strip():
                    error(last_line(err))
                return None
            break
        items = _parse_page(out)
        if items is None:
            return None
        gists.extend(items)
        if len(items) < GISTS_PER_PAGE:
            return gists
        page += 1

    code, out, err = run(
        ["gh", "gist", "list", "--limit", "1000",
         "--json", "id,description,files,public"]
    )
    if code != 0:
        error("Could not fetch your gists from GitHub.")
        if err.strip():
            error(last_line(err))
        else:
            error("Check your internet connection and run: gh auth status")
        return None
    return _parse_page(out)


def folder_name_for_gist(gist):
    """Folder name for a gist.

    Standard language files give the exact shared base name:
    useful-links-fa.md + useful-links-en.md -> useful-links.
    Other existing gists fall back to a readable common stem so
    they can be fetched and synced without extra questions.
    """
    files = [name for name in (gist.get("files") or []) if name]
    standard = base_name_from_files(files)
    if standard:
        return standard
    stems = [Path(name).stem for name in files]
    stems = [
        stem for stem in stems
        if stem and stem not in (".", "..") and "/" not in stem
        and "\\" not in stem
        and not any(ord(char) < 32 or 127 <= ord(char) <= 159
                    for char in stem)
    ]
    if not stems:
        return gist["id"]
    if len(stems) == 1:
        return stems[0]
    prefix = os.path.commonprefix(stems).rstrip("-_.")
    return prefix if len(prefix) >= 3 else stems[0]


def is_standard_gist(gist):
    return base_name_from_files(gist.get("files") or []) is not None
