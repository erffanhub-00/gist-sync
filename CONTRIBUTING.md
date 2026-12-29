# Contributing

Thanks for helping improve gist-sync.

## Development

- Go 1.24+. One executable; no Python, no `gh` CLI.
- Terminal UI and output stay in English.
- The user gives one root; every gist lives in its own direct child
  folder, with files named `<folder>-fa.md` and/or `<folder>-en.md`.
- Adding the other language file to the same folder must sync it to
  the same gist, never create a new one.
- Invalid names are reported exactly; the program does not guess or
  rename files by itself.
- Nothing changes before the user confirms a plan. Blocked or
  unknown items are never touched.
- No token is stored, logged, or put in a URL or argument. The saved
  git sign-in is read in memory only and zeroed after use.
- Run the tests: `go test ./...`
- Vet: `go vet ./...`

Keep `README.md` (English) and `README_fa.md` (Persian) in sync,
including the language-switch link at the top, the jellykit banner
first line, and the exact `## Me` block at the end.
