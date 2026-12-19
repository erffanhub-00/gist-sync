"""The folder model every gist follows.

The user chooses one root folder. Each direct child folder is one
gist, including a single-file gist. The folder name is the shared
base name, and language files are named from it:

    useful-links/
      useful-links-fa.md
      useful-links-en.md

One of those files means a single-language gist. Adding the other
file to the same folder makes the same gist bilingual.
"""

import re
from dataclasses import dataclass
from pathlib import Path

LANGUAGES = ("fa", "en")
_FOLDER_RE = re.compile(r"^[a-z0-9]+(?:-[a-z0-9]+)*$")


@dataclass(frozen=True)
class GistFolder:
    """One direct child folder of the root and what is inside it."""

    path: Path
    files: tuple[Path, ...]
    languages: tuple[str, ...]
    errors: tuple[str, ...]

    @property
    def name(self):
        return self.path.name

    @property
    def valid(self):
        return not self.errors

    @property
    def language_label(self):
        if not self.languages:
            return "no language file"
        return "+".join(language.upper() for language in self.languages)


def expected_file_name(folder_name, language):
    return f"{folder_name}-{language}.md"


def language_of_file(folder_name, file_name):
    """Return 'fa'/'en' for a correctly named language file, else None."""
    for language in LANGUAGES:
        if file_name == expected_file_name(folder_name, language):
            return language
    return None


def base_name_from_files(file_names):
    """Shared base name for standard language files, else None.

    Examples:
      ['useful-links-fa.md'] -> 'useful-links'
      ['useful-links-fa.md', 'useful-links-en.md'] -> 'useful-links'

    A mixed or non-standard set returns None instead of guessing.
    """
    names = [name for name in file_names if name]
    if not names or len(names) > len(LANGUAGES):
        return None
    bases = set()
    languages = set()
    for name in names:
        matched = False
        for language in LANGUAGES:
            suffix = f"-{language}.md"
            if name.endswith(suffix) and len(name) > len(suffix):
                bases.add(name[:-len(suffix)])
                languages.add(language)
                matched = True
                break
        if not matched:
            return None
    if len(bases) != 1 or len(languages) != len(names):
        return None
    base = bases.pop()
    return base if _FOLDER_RE.match(base) else None


def inspect_gist_folder(path):
    """Inspect one folder against the standard model.

    This function only reports; it never renames, moves, or deletes
    anything. A new unlinked folder must be valid before the
    program creates a gist from it.
    """
    path = Path(path)
    errors = []
    if not _FOLDER_RE.match(path.name):
        errors.append(
            "folder name must use lowercase letters, numbers, and hyphens"
        )

    try:
        entries = sorted(path.iterdir(), key=lambda item: item.name)
    except OSError as exc:
        return GistFolder(path, (), (), (f"could not read folder: {exc}",))

    files = []
    languages = []
    for entry in entries:
        if entry.name == ".git":
            continue
        if entry.is_symlink():
            errors.append(f"symlink is not allowed: {entry.name}")
            continue
        if entry.is_dir():
            if not entry.name.startswith("."):
                errors.append(f"unexpected subfolder: {entry.name}/")
            continue
        if not entry.is_file() or entry.name.startswith("."):
            continue
        files.append(entry)
        language = language_of_file(path.name, entry.name)
        if language is None:
            expected = " or ".join(
                expected_file_name(path.name, item) for item in LANGUAGES
            )
            errors.append(f"{entry.name} should be named {expected}")
        else:
            languages.append(language)

    if not files:
        expected = " or ".join(
            expected_file_name(path.name, item) for item in LANGUAGES
        )
        errors.append(f"no language file found; add {expected}")

    return GistFolder(
        path=path,
        files=tuple(files),
        languages=tuple(language for language in LANGUAGES
                        if language in languages),
        errors=tuple(errors),
    )


def child_folders(root):
    """Visible direct child folders of root, sorted by name."""
    root = Path(root)
    if not root.is_dir():
        return []
    try:
        entries = list(root.iterdir())
    except OSError:
        return []
    return sorted(
        (entry for entry in entries
         if entry.is_dir() and not entry.is_symlink()
         and not entry.name.startswith(".")),
        key=lambda entry: entry.name,
    )


def loose_root_files(root):
    """Visible files directly in root; these do not belong to a gist."""
    root = Path(root)
    if not root.is_dir():
        return []
    try:
        entries = list(root.iterdir())
    except OSError:
        return []
    return sorted(
        (entry for entry in entries
         if entry.is_file() and not entry.name.startswith(".")),
        key=lambda entry: entry.name,
    )
