![Gist-Sync](assets/banner-jellykit.svg)

# gist-sync

> [فارسی](README_fa.md)

Manage all your GitHub Gists from one root folder. Give gist-sync the
root, and it fetches every public and secret gist from your logged-in
GitHub account, brings each one into its own folder, and syncs local
and website changes whenever you choose **Auto sync**.

## How it works

You choose one **root** folder. Each direct child folder inside the
root is one gist, including a single-file gist. The folder name is the
shared base name, and the language of each file is marked by its
suffix:

```text
gists/                         <- root you choose
├─ useful-links/
│  ├─ useful-links-fa.md
│  └─ useful-links-en.md
└─ docker-guide/
   └─ docker-guide-fa.md
```

- One language file means a single-language gist.
- Both files mean the same gist, bilingual.
- To add another language later, put the correctly named file in the
  same folder and sync. It joins the same gist; no new gist is made.
- Files do not belong directly in the root.
- Folder names use lowercase English letters, numbers, and hyphens.

Correct:

```text
useful-links/useful-links-fa.md
useful-links/useful-links-en.md
```

Not correct:

```text
useful-links.md
useful-links/links-fa.md
useful-links/useful-links-FA.md
```

gist-sync reports the exact expected name. It does not guess or rename
your files by itself.

## Requirements

- Python 3.9 or newer
- `git`
- GitHub CLI (`gh`)
- A GitHub account logged in through `gh`

Install the tools for your system:

```bash
# Arch Linux
sudo pacman -S github-cli git python

# Debian / Ubuntu
sudo apt install gh git python3

# Fedora
sudo dnf install gh git python3

# macOS
brew install gh git python
```

Log in once and set your git identity:

```bash
gh auth login
git config --global user.name "Your Name"
git config --global user.email "you@example.com"
```

gist-sync stores no token. It uses your existing `gh` login, so it can
see both your public and secret gists.

## Quick start

Clone this repository:

```bash
git clone https://github.com/erffanhub-00/gist-sync.git
cd gist-sync
```

Give it your root folder:

```bash
python3 gist_sync.py setup
```

Type the root path, for example `~/gists` or a folder inside your
Obsidian vault. Press Enter when it asks to fetch all your gists. The
program clones every missing gist into its own folder inside the root.

The root is saved in `~/.config/gist-sync/config.json`, so you only do
this once.

## Daily use

Edit gist files in VS Code, Obsidian, or any editor. Whenever you want
to sync, open the menu:

```bash
python3 gist_sync.py
```

Choose **Auto sync**. It starts immediately and:

- clones gists that exist on GitHub but not in your root;
- commits and pushes local changes;
- pulls edits made on the GitHub website;
- offers valid new folders in the root for gist creation;
- reports invalid folders and misplaced root files with the reason;
- leaves a two-sided conflict untouched for you to resolve.

You can also run the same flow without the menu:

```bash
python3 gist_sync.py auto
```

## Create a new gist

Create a folder and a language file inside your root:

```text
gists/
└─ useful-links/
   └─ useful-links-fa.md
```

Then open the menu and choose **Create new gist**, or run:

```bash
python3 gist_sync.py create useful-links --desc "Useful links"
```

For a secret gist:

```bash
python3 gist_sync.py create useful-links --secret
```

Later, to make it bilingual, add the other language file to the same
folder:

```text
useful-links/useful-links-en.md
```

Then run **Auto sync**. The English file is added to the same gist.

## Menu

Run `python3 gist_sync.py` and use the arrow keys:

| Option | What it does |
|---|---|
| Auto sync | Fetch missing gists and sync every change |
| Create new gist | Create a gist from a valid new folder in the root |
| Delete a gist | Pick from a fresh GitHub list and delete after confirmation |
| List all gists | Show public and secret gists |
| Clone all gists | Clone every missing gist into the root |
| Status | Show folders, languages, changes, and naming problems |
| Sync all | Pull, commit, and push linked gist folders |
| About Me | Show the author's links |
| Change root folder | Choose a different root and fetch gists into it |
| Exit | Close the menu |

## Commands

| Command | What it does |
|---|---|
| `python3 gist_sync.py` | Open the arrow-key menu |
| `python3 gist_sync.py auto` | Fetch missing gists and sync every change |
| `python3 gist_sync.py setup [root]` | Choose or change the root |
| `python3 gist_sync.py list` | List public and secret gists |
| `python3 gist_sync.py clone` | Clone missing gists into the root |
| `python3 gist_sync.py status` | Show status and naming problems |
| `python3 gist_sync.py sync` | Sync linked gist folders |
| `python3 gist_sync.py create <folder>` | Create a gist from a folder in the root |
| `python3 gist_sync.py --root <path> status` | Use another root for one run |
| `python3 gist_sync.py --version` | Show the version |

Terminal output is English so it renders correctly in every terminal.

## Safety

- A failed push leaves the commit unpushed; the next sync retries it.
- Website edits are pulled only as a clean fast-forward.
- If a gist changed both locally and on GitHub, gist-sync stops for
  that gist instead of guessing a merge.
- Possible secret files and obvious token content are refused before
  create or sync.
- Symlinked gist folders are not followed.
- Delete uses a fresh list from GitHub, defaults to No, and removes a
  local folder only when its remote proves it belongs to that gist.

## Troubleshooting

**`gh` is not logged in**

Run `gh auth login`, then try again.

**Git does not know who you are**

Set `user.name` and `user.email` as shown in Requirements.

**Invalid gist folder**

Check that the folder is directly inside the root and contains
`<folder>-fa.md` and/or `<folder>-en.md`, with no extra visible files
or subfolders.

**A file is reported as misplaced**

Move it into its own gist folder inside the root and give it the
standard language name.

**Changed both here and on GitHub**

Open that gist folder, resolve the difference yourself, then run
**Auto sync** again. gist-sync will not overwrite either side.

**Use a different root**

Run `python3 gist_sync.py setup` again, or use `--root <path>` for one
command.

## Development

The program uses only the Python standard library.

```bash
python3 -m compileall gist_sync.py gist_sync
python3 -m unittest discover -s tests -v
```

Tests use a fake `gh` and local git remotes. They do not touch the
network or a real GitHub account.

## License

MIT. See [LICENSE](LICENSE).

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
