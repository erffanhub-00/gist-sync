# Contributing

Thanks for helping improve gist-sync.

## Development

- Python 3.9+, standard library only — no pip packages.
- Terminal output stays in English.
- The user gives one root; every gist lives in its own direct child
  folder, with files named `<folder>-fa.md` and/or `<folder>-en.md`.
- Adding the other language file to the same folder must sync it to
  the same gist, never create a new one.
- Invalid names are reported exactly; the program does not guess or
  rename files by itself.
- Run the tests: `python3 -m unittest discover -s tests -v`
- Syntax check: `python3 -m compileall gist_sync.py gist_sync`

Keep `README.md` (English) and `README_fa.md` (Persian) in sync,
including the language-switch link at the top and the `## Me` block at
the end.
