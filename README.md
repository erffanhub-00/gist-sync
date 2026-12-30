![Gist-Sync](assets/banner-jellykit.svg)

# gist-sync

> [فارسی](README_fa.md)

Manage all your GitHub Gists from one root folder. One executable, no
Python, no `gh` CLI: gist-sync reads your saved git sign-in in memory
only, fetches every public and secret gist from your GitHub account,
brings each one into its own folder, and syncs local and website
changes — only after you confirm a plan.

## How it works

You choose one **root** folder. Each direct child folder inside the
root is one gist, including a single-file gist. The folder name is the
shared base name, and the language of each file is marked by its
suffix:

```text
gists/                         <- root you choose
  useful-links/
    useful-links-fa.md
    useful-links-en.md
  docker-notes/
    docker-notes-fa.md
```

One language file means a single-language gist. Adding the other
language file to the same folder adds it to the **same** gist — never
a new one.

Every run follows the same safe flow:

1. **Scan** — check GitHub and every folder. Nothing changes.
2. **Report** — up to date / ready with every change listed / blocked
   with the exact reason and what to do.
3. **Plan** — tick or untick each item. Nothing has changed yet.
4. **Confirm** — only ticked items run, each rechecked right before
   it runs and verified afterwards.

Blocked or unknown items (offline, changed on both sides, detached
HEAD, custom git hooks, possible secrets, …) are never touched.

## Install

Download the executable for your system from the
[latest release](https://github.com/erffanhub-00/gist-sync/releases),
or build it yourself with Go 1.24+:

```bash
go build -o gist-sync .
```

You also need **git** installed and signed in once, so Git Credential
Manager (Windows) or your credential helper holds your GitHub sign-in:

```bash
git clone https://github.com/<you>/<a-private-repo>.git   # once, to sign in
```

gist-sync never asks for a token and never stores one. The saved
sign-in is read in memory for the GitHub API calls and wiped after.

## First run

Run `gist-sync` with no arguments. If you used an older version, your
saved root is adopted automatically and shown in the header. On a
fresh start the root picker opens with a suggested folder already
filled in (usually `~/gists`, or the folder you are standing in when
it already holds gist folders) — press `Enter` to accept it, `Tab`
to cycle other suggestions, or type/paste your own path (`Ctrl+V`
and right-click paste work). A live preview shows what will happen
there before anything is created. Then the scan report opens.

## Daily use

The menu opens with the scan report already shown:

| Menu | What it does |
|---|---|
| Sync all | Plan for everything ready; confirm, then run |
| Sync one gist | Pick one folder, sync only that |
| Gist details | Branch, ahead/behind, changed files with +/-, diff, commits, actions |
| Create new gist | Name it in the app; folder and starter file are made for you, then publish |
| Delete a gist | Delete on GitHub; a dirty local folder is protected |
| Open root folder | Show the gists root in your file manager |
| Change root | Pick another root; nothing is moved unless you confirm |
| About / Exit | |

Keys: `↑↓` choose, `1`–`9` jump, `Enter` open, `Space` tick/untick in
a plan, `e` edit the commit message, `d` gist details, `r` rescan,
`o` open in browser, `y` copy link, `f` open folder, mouse click
and wheel work everywhere, `Esc` goes back changing
nothing, `q` quits.

In **Gist details** you see exactly what changed, file by file, with
the diff. Tick the files a commit should include, edit the commit
message, then pull/push/sync from that page. Nothing is committed
that was not shown to you.

## Commands

```text
gist-sync                     open the menu (scan report first)
gist-sync auto                scan everything, confirm a plan, sync
gist-sync setup [root]        choose the root folder
gist-sync list                list all your gists on GitHub
gist-sync clone               clone missing gists into the root
gist-sync status              scan report only, changes nothing
gist-sync sync [name]         sync every linked gist, or one named folder
gist-sync create <folder>     create a gist from a folder in the root
gist-sync --version
```

Flags: `--root <folder>` (this run only), `--dry-run` (report and
plan only), `--yes` (run without asking; new gists become secret),
`--secret` and `--desc <text>` with `create`. Without `--yes`, a
non-interactive run never confirms anything by itself.

## Creating a new gist

Choose **Create new gist** and name it in the app: pick the fa/en
files, public or secret (secret is the safe default), and a
description if you want. gist-sync creates the folder and starter
file(s) for you, then you can open the file in your editor and
publish now or later.

Already have the files? Make a folder inside the root yourself, for
example `useful-links/` with `useful-links-fa.md` and/or
`useful-links-en.md` inside, then choose **Create new gist** (or run
Sync all) and confirm.

Invalid folder or file names are reported exactly, with the fix —
gist-sync never guesses or renames your files.

## Safety

- Nothing changes before you confirm a plan; each item is rechecked
  against the approved state and verified after it runs.
- Website edits are pulled fast-forward only. Changed on both sides
  means blocked, never overwritten or merged for you.
- Whitespace-only changes are reported, not committed.
- Possible secret files (by name or obvious token content, including
  inside unpushed commits) block publishing.
- Only `https://gist.github.com` remotes are synced. Custom hooks,
  filters, or config that would run programs block the folder.
- Deleting a gist never removes a local folder with uncommitted or
  unpushed work without an extra explicit confirmation.
- Interrupted creates/clones are recovered (restore/relink), never
  silently deleted.
- One run per root at a time (lock file with stale recovery).
- No token is stored, logged, or put in a URL or argument.

## Troubleshooting

- **"No saved GitHub sign-in was found"** — sign in once with git
  (clone a private repo) so the credential helper stores it.
- **Blocked items** — the report says exactly why and what to do.
  Fix that one thing, then press `r` to rescan.
- **Changed both here and on GitHub** — compare the folder with the
  gist on GitHub, keep the version you want, then scan again.
- **Root on a missing drive** — plug the drive in, or Change root.

## License

MIT — see [LICENSE](LICENSE).

---

## Me
[![Telegram](https://img.shields.io/badge/Telegram-erffan__hub-blue?style=for-the-badge&logo=telegram)](https://t.me/erffan_hub)
[![Twitter](https://img.shields.io/badge/Twitter-@Erffanhub__00-000000?style=for-the-badge&logo=x&logoColor=white)](https://x.com/Erffanhub_00)
[![Gist](https://img.shields.io/badge/Gist-Profile-000000?style=for-the-badge&logo=github)](https://gist.github.com/erffanhub-00)
[![Github](https://img.shields.io/badge/Github-Profile-000000?style=for-the-badge&logo=github)](https://github.com/erffanhub-00)
