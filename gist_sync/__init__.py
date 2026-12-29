"""gist-sync: manage all your GitHub Gists from one root folder.

One module per job:

- model: root/folder/language naming rules
- output: terminal output (colors only on a terminal, English only)
- config: the saved root folder choice
- gitutil: running git and reading its answers
- github: talking to GitHub through the `gh` CLI
- local: linked gist folders, secret scanning
- engine: scan -> plan -> confirm -> execute -> verify, root lock
- ui: menus, prompts, and paged lists
- commands: setup, list, clone, status, sync, create, auto
- menu: the arrow-key menu
- cli: argument parsing and the entry point
"""

__version__ = "2.1.0"
