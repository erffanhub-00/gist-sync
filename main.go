// gist-sync manages all your GitHub Gists from one root folder: each
// gist lives in its own folder with <folder>-fa.md and/or
// <folder>-en.md files. It scans first, shows a report and a plan,
// and changes nothing until you confirm. No Python, no gh CLI: one
// executable, your saved git sign-in, and the GitHub API.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erffanhub-00/gist-sync/internal/core"
	"github.com/erffanhub-00/gist-sync/internal/gitx"
	"github.com/erffanhub-00/gist-sync/internal/tui"
)

const version = "3.0.2"

type options struct {
	command string
	args    []string
	root    string
	yes     bool
	dryRun  bool
	secret  bool
	desc    string
}

func usage() {
	fmt.Print(`gist-sync ` + version + ` — manage all your GitHub Gists from one root folder.

Usage:
  gist-sync                     open the menu (scan report first)
  gist-sync auto                scan everything, confirm a plan, sync
  gist-sync setup [root]        choose the root folder
  gist-sync list                list all your gists on GitHub
  gist-sync clone               clone missing gists into the root
  gist-sync status              scan report only, changes nothing
  gist-sync sync [name]         sync every linked gist, or one named folder
  gist-sync create <folder>     create a gist from a folder in the root
  gist-sync --version

Flags:
  --root <folder>   root folder for this run only (--base-dir also works)
  --dry-run         show the report and plan, change nothing
  --yes             run the plan without asking (automation opt-in;
                    new gists are created secret with no description)
  --secret          with create: make a secret gist (default public)
  --desc <text>     with create: gist description (English)

Each gist lives in its own folder inside the root, with files named
<folder>-fa.md and/or <folder>-en.md. Nothing changes before you
confirm a plan. Your GitHub sign-in is read from git's credential
helper in memory only; no token is stored.
`)
}

func parseArgs(argv []string) (*options, error) {
	o := &options{}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--version" || arg == "-version" || arg == "version":
			o.command = "version"
		case arg == "--help" || arg == "-h" || arg == "help":
			o.command = "help"
		case arg == "--yes":
			o.yes = true
		case arg == "--dry-run":
			o.dryRun = true
		case arg == "--secret":
			o.secret = true
		case arg == "--root" || arg == "--base-dir":
			if i+1 >= len(argv) {
				return nil, fmt.Errorf("%s needs a folder", arg)
			}
			i++
			o.root = argv[i]
		case strings.HasPrefix(arg, "--root="):
			o.root = strings.TrimPrefix(arg, "--root=")
		case strings.HasPrefix(arg, "--base-dir="):
			o.root = strings.TrimPrefix(arg, "--base-dir=")
		case arg == "--desc":
			if i+1 >= len(argv) {
				return nil, fmt.Errorf("--desc needs a text")
			}
			i++
			o.desc = argv[i]
		case strings.HasPrefix(arg, "--desc="):
			o.desc = strings.TrimPrefix(arg, "--desc=")
		case strings.HasPrefix(arg, "-"):
			return nil, fmt.Errorf("unknown flag %s (try --help)", arg)
		case o.command == "":
			o.command = arg
		default:
			o.args = append(o.args, arg)
		}
	}
	return o, nil
}

var stdinReader = bufio.NewReader(os.Stdin)

func isTTY() bool {
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// askYesNo: no terminal means No, always. Invalid answers re-ask.
func askYesNo(question string, def bool) bool {
	if !isTTY() {
		return false
	}
	hint := "[Y/n]"
	if !def {
		hint = "[y/N]"
	}
	for try := 0; try < 3; try++ {
		fmt.Printf("%s %s ", question, hint)
		line, err := stdinReader.ReadString('\n')
		if err != nil && line == "" {
			return false
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		switch answer {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		fmt.Println("Please answer y or n.")
	}
	return false
}

func promptLine(question string) string {
	if !isTTY() {
		return ""
	}
	fmt.Print(question)
	line, _ := stdinReader.ReadString('\n')
	return strings.TrimSpace(line)
}

// resolveRoot: --root, then saved, then ask once (default ~/gists).
// create=false (status) never creates a missing root. With no saved
// root and no terminal, it refuses to guess: the user must name the
// root once via setup or --root.
func resolveRoot(o *options) (string, error) { return resolveRootMode(o, true) }

func resolveRootMode(o *options, create bool) (string, error) {
	check := func(root string) (string, error) {
		if !create {
			if info, err := os.Stat(root); err != nil || !info.IsDir() {
				return "", fmt.Errorf("root folder %s does not exist. Run: gist-sync setup", root)
			}
			return root, nil
		}
		return root, core.ValidateRoot(root)
	}
	if o.root != "" {
		return check(core.ExpandFolder(o.root))
	}
	if saved := core.SavedRoot(); saved != "" {
		return check(core.ExpandFolder(saved))
	}
	if !isTTY() {
		return "", fmt.Errorf("no gists root chosen yet. Run: gist-sync setup <root-folder>  (or pass --root <folder>)")
	}
	def := core.DefaultRoot()
	root := def
	fmt.Println("Choose one root folder. Each gist will live in its own folder inside it.")
	if answer := promptLine(fmt.Sprintf("Root folder for your gists? [%s] ", def)); answer != "" {
		root = core.ExpandFolder(answer)
	}
	if _, err := check(root); err != nil {
		return "", err
	}
	if err := core.SaveRoot(root); err == nil {
		fmt.Println("Saved your gists root:", root)
	}
	return root, nil
}

func withLock(root string, fn func() int) int {
	release, notice, err := core.AcquireLock(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gist-sync:", err)
		return 1
	}
	defer release()
	if notice != "" {
		fmt.Println(notice)
	}
	return fn()
}

// confirmPlanCLI shows the plan and lets the user toggle by number.
func confirmPlanCLI(actions []*core.Action) bool {
	fmt.Print(core.RenderPlan(actions))
	if !isTTY() {
		return false
	}
	for {
		answer := strings.ToLower(promptLine(
			"Enter = run this plan, numbers = toggle items (e.g. 2 4), m<number> = edit commit message, q = cancel: "))
		switch answer {
		case "", "y", "yes":
			for _, a := range actions {
				if a.Selected {
					return true
				}
			}
			return false
		case "q", "n", "no":
			return false
		}
		if strings.HasPrefix(answer, "m") {
			if n, err := strconv.Atoi(strings.TrimSpace(answer[1:])); err == nil &&
				n >= 1 && n <= len(actions) &&
				actions[n-1].Kind == core.ActionCommitPush {
				if text := promptLine("Commit message [" + actions[n-1].CommitMessage + "]: "); text != "" {
					actions[n-1].CommitMessage = text
					for i, line := range actions[n-1].Detail {
						if strings.HasPrefix(line, "commit message:") {
							actions[n-1].Detail[i] = "commit message: " + text
						}
					}
				}
				fmt.Print(core.RenderPlan(actions))
				continue
			}
			fmt.Println("Only a commit-push item has a commit message to edit (for example m1).")
			continue
		}
		fields := strings.Fields(strings.ReplaceAll(answer, ",", " "))
		valid := len(fields) > 0
		for _, f := range fields {
			n, err := strconv.Atoi(f)
			if err != nil || n < 1 || n > len(actions) {
				valid = false
			}
		}
		if !valid {
			fmt.Println("Please enter item numbers, Enter to run, or q to cancel.")
			continue
		}
		for _, f := range fields {
			n, _ := strconv.Atoi(f)
			actions[n-1].Selected = !actions[n-1].Selected
		}
		fmt.Print(core.RenderPlan(actions))
	}
}

func createPromptCLI(o *options) func(a *core.Action) error {
	return func(a *core.Action) error {
		if o.yes {
			a.CreateSecret, a.CreateDesc, a.CreateAsked = true, "", true
			return nil
		}
		if !askYesNo(fmt.Sprintf("Create a new gist from %s/?", a.Name), true) {
			return fmt.Errorf("skipped by you")
		}
		choice := promptLine("Public (1) or secret (2)? [2] ")
		a.CreateSecret = choice != "1"
		a.CreateDesc = promptLine("Description, in English (Enter for none): ")
		a.CreateAsked = true
		return nil
	}
}

// runPlanCLI: report -> plan -> confirm -> execute. Exit code out.
func runPlanCLI(ctx context.Context, svc *core.Service, root string, scan *core.Scan, o *options) int {
	fmt.Print(core.RenderReport(scan))
	if len(scan.Actions) == 0 {
		if len(scan.Blocked) > 0 {
			fmt.Println("Nothing safe to run; fix the blocked items above.")
			return 1
		}
		fmt.Println("Everything is up to date.")
		return 0
	}
	if o.dryRun {
		fmt.Print(core.RenderPlan(scan.Actions))
		fmt.Println("Dry run: nothing was changed.")
		if len(scan.Blocked) > 0 {
			return 1
		}
		return 0
	}
	if o.yes {
		fmt.Print(core.RenderPlan(scan.Actions))
		fmt.Println("Running the plan (--yes).")
	} else if !confirmPlanCLI(scan.Actions) {
		fmt.Println("Cancelled. Nothing was changed.")
		if len(scan.Blocked) > 0 {
			return 1
		}
		return 0
	}
	results := svc.ExecutePlan(ctx, root, scan.Actions, core.ExecuteOptions{
		OnResult: func(r core.Result) {
			mark := map[string]string{"ok": "✓", "skipped": "·", "failed": "✗"}[r.Status]
			fmt.Printf("%s %s: %s\n", mark, r.Name, r.Message)
		},
		CreatePrompt: createPromptCLI(o),
	})
	failures := 0
	for _, r := range results {
		if r.Status == "failed" {
			failures++
		}
	}
	if ctx.Err() != nil {
		fmt.Println("Stopped. Items above show exactly what finished; scan again to see the real state.")
		return 1
	}
	if failures > 0 || len(scan.Blocked) > 0 {
		fmt.Printf("Done, with %d failure(s)", failures)
		if len(scan.Blocked) > 0 {
			fmt.Printf(" and %d blocked item(s)", len(scan.Blocked))
		}
		fmt.Println(".")
		return 1
	}
	fmt.Println("Done. Everything selected is synced and verified.")
	return 0
}

func main() {
	o, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "gist-sync:", err)
		os.Exit(2)
	}
	switch o.command {
	case "version":
		fmt.Println("gist-sync", version)
		return
	case "help":
		usage()
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	svc := core.ProductionService(gitx.New())
	if exe, err := os.Executable(); err == nil {
		svc.ExePath = exe
	}

	switch o.command {
	case "", "menu":
		if !isTTY() {
			fmt.Fprintln(os.Stderr, "gist-sync: menu mode needs a terminal. Run it in a terminal, or use auto mode instead: gist-sync auto")
			os.Exit(1)
		}
		root := ""
		needSetup := false
		setupMsg := ""
		if o.root != "" {
			root = core.ExpandFolder(o.root)
		} else if saved := core.SavedRoot(); saved != "" {
			// Adopt the existing root silently; header shows it.
			root = core.ExpandFolder(saved)
		} else {
			needSetup = true
			if cwd, err := os.Getwd(); err == nil {
				if candidate := core.DetectRootCandidate(cwd); candidate != "" {
					root = candidate
					setupMsg = "Detected gist folders here, so this folder is suggested as your root. Press Enter to use it, or type another path."
				}
			}
			if root == "" {
				root = core.DefaultRoot()
			}
		}
		if !needSetup {
			if err := core.ValidateRoot(root); err != nil {
				if o.root != "" {
					fmt.Fprintln(os.Stderr, "gist-sync:", err)
					os.Exit(1)
				}
				// Saved root is unusable now (drive missing, not
				// writable, ...): open the picker with the reason
				// instead of crashing. Nothing is created or locked
				// until the user confirms a root in the TUI.
				needSetup = true
				setupMsg = err.Error() + " Pick a usable root folder below."
				root = core.DefaultRoot()
			}
		}
		holder := &tui.LockHolder{}
		defer func() {
			if holder.Release != nil {
				holder.Release()
			}
		}()
		if !needSetup {
			// Known root: lock it for the whole session. On first
			// run nothing is created or locked until the user
			// confirms the root in the picker.
			release, notice, err := core.AcquireLock(root)
			if err != nil {
				fmt.Fprintln(os.Stderr, "gist-sync:", err)
				os.Exit(1)
			}
			holder.Release = release
			if notice != "" {
				fmt.Println(notice)
			}
		}
		program := tea.NewProgram(
			tui.New(svc, root, needSetup, version, holder, setupMsg),
			tea.WithAltScreen(), tea.WithMouseCellMotion())
		if _, err := program.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}

	case "setup":
		if saved := core.SavedRoot(); saved != "" {
			fmt.Println("Current gists root:", saved)
		}
		chosen := o.root
		if len(o.args) > 0 {
			chosen = o.args[0]
		}
		var root string
		if chosen != "" {
			root = core.ExpandFolder(chosen)
		} else if isTTY() {
			fmt.Println("Choose one root folder. Each gist will live in its own folder inside it.")
			answer := promptLine(fmt.Sprintf("Root folder for your gists? [%s] ", core.DefaultRoot()))
			if answer == "" {
				root = core.DefaultRoot()
			} else {
				root = core.ExpandFolder(answer)
			}
		} else {
			root = core.DefaultRoot()
		}
		if err := core.ValidateRoot(root); err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		if err := core.SaveRoot(root); err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		fmt.Println("Gists root set to:", root)
		fmt.Println("Each gist will live in its own folder inside that root.")
		if o.yes || askYesNo("Fetch all your gists into this root now?", true) {
			os.Exit(withLock(root, func() int { return cloneFlow(ctx, svc, root, o) }))
		}

	case "list":
		account, gists, err := svc.Source(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		if len(gists) == 0 {
			fmt.Println("No gists found.")
			return
		}
		fmt.Printf("Your gists (%d, account %s):\n", len(gists), account)
		for _, g := range gists {
			fmt.Println(" ", core.FormatGist(g))
		}

	case "clone":
		root, err := resolveRoot(o)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		fmt.Println("Using root:", root)
		os.Exit(withLock(root, func() int { return cloneFlow(ctx, svc, root, o) }))

	case "status":
		root, err := resolveRootMode(o, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		fmt.Println("Using root:", root)
		scan := svc.Scan(ctx, root, core.ScanOptions{IncludeNew: true})
		fmt.Print(core.RenderReport(scan))
		if len(scan.Blocked) > 0 || !scan.GitHubOK {
			os.Exit(1)
		}

	case "sync":
		root, err := resolveRoot(o)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		fmt.Println("Using root:", root)
		only := ""
		if len(o.args) > 0 {
			only = o.args[0]
		}
		os.Exit(withLock(root, func() int {
			scan := svc.Scan(ctx, root, core.ScanOptions{IncludeNew: false, OnlyName: only})
			if only != "" && len(scan.Actions) == 0 && len(scan.Blocked) == 0 &&
				len(scan.UpToDate) == 0 && len(scan.Notes) == 0 {
				fmt.Fprintf(os.Stderr, "gist-sync: no gist folder named %q in the root\n", only)
				return 1
			}
			return runPlanCLI(ctx, svc, root, scan, o)
		}))

	case "auto":
		root, err := resolveRoot(o)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		fmt.Println("Using root:", root)
		os.Exit(withLock(root, func() int {
			scan := svc.Scan(ctx, root, core.ScanOptions{IncludeNew: true})
			if !scan.GitHubOK {
				fmt.Fprintln(os.Stderr, "gist-sync: could not list your gists:", scan.GitHubErr)
				return 1
			}
			return runPlanCLI(ctx, svc, root, scan, o)
		}))

	case "create":
		if len(o.args) == 0 {
			fmt.Fprintln(os.Stderr, "gist-sync: create needs a folder name inside the root")
			os.Exit(2)
		}
		root, err := resolveRoot(o)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gist-sync:", err)
			os.Exit(1)
		}
		folder := core.ExpandFolder(o.args[0])
		if _, err := os.Stat(folder); err != nil {
			folder = filepath.Join(root, o.args[0])
		}
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			fmt.Fprintf(os.Stderr, "gist-sync: folder not found: %s\nCreate it inside the root first: %s\n", o.args[0], root)
			os.Exit(1)
		}
		if filepath.Dir(folder) != root {
			fmt.Fprintf(os.Stderr, "gist-sync: a new gist folder must be directly inside the root folder (%s)\n", root)
			os.Exit(1)
		}
		fmt.Println("Using root:", root)
		inspected := core.InspectFolder(folder)
		if !inspected.Valid() {
			fmt.Fprintf(os.Stderr, "gist-sync: %s: invalid gist folder\n", filepath.Base(folder))
			for _, e := range inspected.Errors {
				fmt.Fprintln(os.Stderr, " ", e)
			}
			os.Exit(1)
		}
		if o.dryRun {
			fmt.Printf("Dry run: would create a gist from %s/. Nothing was changed.\n", filepath.Base(folder))
			return
		}
		vis := "public"
		if o.secret {
			vis = "secret"
		}
		if !o.yes && !askYesNo(fmt.Sprintf("Create a new %s gist from %s/?", vis, filepath.Base(folder)), true) {
			fmt.Println("Cancelled. Nothing was changed.")
			return
		}
		os.Exit(withLock(root, func() int {
			action := &core.Action{
				Kind: core.ActionCreate, Name: filepath.Base(folder),
				Path: folder, Selected: true,
				Snapshot:     core.SnapshotFolder(folder),
				CreateAsked:  true,
				CreateSecret: o.secret,
				CreateDesc:   o.desc,
			}
			results := svc.ExecutePlan(ctx, root, []*core.Action{action}, core.ExecuteOptions{
				OnResult: func(r core.Result) {
					fmt.Printf("%s: %s\n", r.Name, r.Message)
				},
			})
			if len(results) == 1 && results[0].Status == "ok" {
				return 0
			}
			return 1
		}))

	default:
		fmt.Fprintf(os.Stderr, "gist-sync: unknown command %q (try --help)\n", o.command)
		os.Exit(2)
	}
}

func cloneFlow(ctx context.Context, svc *core.Service, root string, o *options) int {
	scan := svc.Scan(ctx, root, core.ScanOptions{IncludeNew: false})
	if !scan.GitHubOK {
		fmt.Fprintln(os.Stderr, "gist-sync: could not list your gists:", scan.GitHubErr)
		return 1
	}
	var kept []*core.Action
	for _, a := range scan.Actions {
		if a.Kind == core.ActionClone || a.Kind == core.ActionRelink || a.Kind == core.ActionRestore {
			kept = append(kept, a)
		}
	}
	scan.Actions = kept
	return runPlanCLI(ctx, svc, root, scan, o)
}
