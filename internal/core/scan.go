package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

const (
	maxScanWorkers = 8
	gitTimeout     = 30 * time.Second
	fetchTimeout   = 60 * time.Second
	fetchStall     = 30 * time.Second
)

// ScanOptions controls one scan.
type ScanOptions struct {
	IncludeNew bool   // offer create actions for new folders
	OnlyName   string // classify only this linked folder
	OnStep     func(step string)
}

// git runs one git command in dir.
func (s *Service) git(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	return s.Git.Run(ctx, gitx.Options{Dir: dir, Timeout: timeout}, args...)
}

func isGitFolder(path string) bool {
	info, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

var gistRemoteRe = regexp.MustCompile(
	`^https://gist\.github\.com/(?:[A-Za-z0-9-]+/)?([0-9a-f]{32})(?:\.git)?/?$`)

// GistRemoteID returns the gist id from origin when origin is an
// https gist.github.com remote, else "". Read from .git/config
// directly: no git command runs in the folder for identity checks.
func (s *Service) GistRemoteID(ctx context.Context, path string) string {
	m := gistRemoteRe.FindStringSubmatch(s.originURL(ctx, path))
	if m == nil {
		return ""
	}
	return m[1]
}

// originURL returns the raw origin URL from .git/config.
func (s *Service) originURL(ctx context.Context, path string) string {
	return parseGitConfig(path)["remote.origin.url"]
}

// LocalGistMap maps gist id -> local folder, recognised by remote.
func (s *Service) LocalGistMap(ctx context.Context, root string) map[string]string {
	out := map[string]string{}
	for _, path := range ChildFolders(root) {
		if !isGitFolder(path) {
			continue
		}
		if id := s.GistRemoteID(ctx, path); id != "" {
			out[id] = path
		}
	}
	return out
}

func dirtyLines(ctx context.Context, s *Service, path string) ([]string, error) {
	out, err := s.git(ctx, path, gitTimeout, "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	sort.Strings(lines)
	return lines, nil
}

func (s *Service) headSHA(ctx context.Context, path string) string {
	out, err := s.git(ctx, path, gitTimeout, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (s *Service) upstreamSHA(ctx context.Context, path string) string {
	out, err := s.git(ctx, path, gitTimeout, "rev-parse", "--verify", "@{u}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (s *Service) commitCount(ctx context.Context, path string) int {
	out, err := s.git(ctx, path, gitTimeout, "rev-list", "--count", "HEAD")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}

func inProgressState(path string) string {
	gitDir := filepath.Join(path, ".git")
	for _, c := range []struct{ marker, label string }{
		{"MERGE_HEAD", "a merge is in progress"},
		{"CHERRY_PICK_HEAD", "a cherry-pick is in progress"},
		{"REVERT_HEAD", "a revert is in progress"},
		{"rebase-merge", "a rebase is in progress"},
		{"rebase-apply", "a rebase is in progress"},
	} {
		if _, err := os.Lstat(filepath.Join(gitDir, c.marker)); err == nil {
			return c.label
		}
	}
	return ""
}

// newFileErrors: newly added files must follow the naming model.
// Tracked legacy files are left alone.
func newFileErrors(folder string, dirty []string) []string {
	var errs []string
	name := filepath.Base(folder)
	for _, line := range dirty {
		if !strings.HasPrefix(line, "?? ") {
			continue
		}
		file := strings.Trim(strings.TrimSpace(line[3:]), `"`)
		if strings.HasSuffix(file, "/") {
			errs = append(errs, "unexpected subfolder: "+file)
		} else if LanguageOfFile(name, file) == "" {
			errs = append(errs, fmt.Sprintf("%s should be named %s or %s",
				file, expectedFileName(name, "fa"), expectedFileName(name, "en")))
		}
	}
	return errs
}

func (s *Service) isWhitespaceOnly(ctx context.Context, path string, dirty []string) bool {
	for _, line := range dirty {
		if strings.HasPrefix(line, "??") {
			return false
		}
	}
	_, err := s.git(ctx, path, gitTimeout,
		"diff", "HEAD", "--quiet", "--ignore-all-space")
	return err == nil
}

// dangerousConfig returns a reason when the folder's own git config or
// hooks could run programs during fetch/pull/push/commit.
// customHookReason checks .git/hooks from the filesystem (samples
// never count).
func customHookReason(path string) string {
	hooksDir := filepath.Join(path, ".git", "hooks")
	if entries, err := os.ReadDir(hooksDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && !strings.HasSuffix(e.Name(), ".sample") {
				return fmt.Sprintf("this folder has a custom git hook (%s), a program git would run; gist-sync will not touch it until the hook is removed", e.Name())
			}
		}
	}
	return ""
}

func (s *Service) dangerousConfig(ctx context.Context, path string) string {
	if reason := customHookReason(path); reason != "" {
		return reason
	}
	// Local config keys that name programs or transports, read from
	// .git/config directly.
	{
		for key, value := range parseGitConfig(path) {
			switch {
			case key == "core.sshcommand" && value != "":
				return "this folder's git config sets core.sshCommand (a program git would run); gist-sync will not touch it until that setting is removed"
			case key == "core.gitproxy" && value != "":
				return "this folder's git config sets core.gitProxy (a program git would run); gist-sync will not touch it until that setting is removed"
			case key == "core.fsmonitor" && value != "":
				return "this folder's git config sets core.fsmonitor (a program git would run); gist-sync will not touch it until that setting is removed"
			case key == "core.hookspath" && value != "":
				return "this folder's git config sets core.hooksPath (custom git hooks); gist-sync will not touch it until that setting is removed"
			case key == "credential.helper" && value != "":
				return "this folder's git config sets its own credential helper (a program git would run); gist-sync will not touch it until that setting is removed"
			case strings.HasPrefix(key, "include.path") || strings.HasPrefix(key, "includeif."):
				return "this folder's git config includes another config file, so its real settings are hidden; gist-sync will not touch it until the include is removed"
			case strings.HasPrefix(key, "protocol.") && strings.HasSuffix(key, ".allow") &&
				strings.EqualFold(value, "always"):
				return "this folder's git config allows extra git transports; gist-sync will not touch it until that setting is removed"
			}
		}
	}
	// Custom filter drivers (effective config); lfs is expected.
	out, err := s.git(ctx, path, gitTimeout, "config", "--get-regexp", `^filter\.`)
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			key, _, _ := strings.Cut(line, " ")
			parts := strings.Split(key, ".")
			if len(parts) >= 3 && parts[1] != "lfs" {
				return fmt.Sprintf("this folder has a custom git filter (%s), a program that transforms files; gist-sync will not touch it until the filter is removed", parts[1])
			}
		}
	}
	return ""
}

type classifyResult struct {
	action  *Action
	blocked *Blocked
	note    string
	upToDat bool
}

// classifyLinked decides one linked clone's state. gistIDs nil means
// the GitHub list is unavailable (orphan check skipped).
func (s *Service) classifyLinked(ctx context.Context, path string, gistIDs map[string]bool, duplicates map[string][]string) classifyResult {
	name := filepath.Base(path)
	block := func(reasons ...string) classifyResult {
		return classifyResult{blocked: &Blocked{Name: name, Reasons: reasons}}
	}

	if s.ExePath != "" {
		if rel, err := filepath.Rel(path, s.ExePath); err == nil &&
			rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return block("gist-sync itself is inside this folder, so it will not sync it; move the program elsewhere")
		}
	}
	// Custom hooks are checked from the filesystem before any git
	// command runs in this folder.
	if reason := customHookReason(path); reason != "" {
		return block(reason)
	}
	// Remotes: exactly one, origin, https gist.github.com.
	remotes := remoteNames(path)
	if len(remotes) > 1 {
		return block(fmt.Sprintf(
			"this folder has %d git remotes (%s); gist-sync only syncs a folder whose only remote is origin. Remove the extra remote first",
			len(remotes), strings.Join(remotes, ", ")))
	}
	gistID := s.GistRemoteID(ctx, path)
	if gistID == "" {
		if len(remotes) == 0 {
			return block("this folder is a git repo with no remote on GitHub; clone the gist again or set the origin remote")
		}
		return block("this folder is a git repo but its origin is not an https://gist.github.com remote; it is never touched. " +
			"What to do: point origin at https://gist.github.com/<gist-id>.git, or move the folder out of the root")
	}
	if names, dup := duplicates[gistID]; dup {
		return block(fmt.Sprintf(
			"two local folders are linked to the same gist (%s); neither is synced until you remove or rename one",
			strings.Join(names, ", ")))
	}
	if gistIDs != nil && !gistIDs[gistID] {
		return block("this gist no longer exists on GitHub (orphan folder); nothing is pushed or deleted automatically. " +
			"What to do: keep the folder as a local copy, or delete it yourself if you no longer need it")
	}
	if state := inProgressState(path); state != "" {
		return block(state + "; finish or abort it first, then run again")
	}
	if reason := s.dangerousConfig(ctx, path); reason != "" {
		return block(reason)
	}
	if _, err := s.git(ctx, path, gitTimeout, "symbolic-ref", "--quiet", "--short", "HEAD"); err != nil {
		return block("detached HEAD (not on a branch); check out the gist branch first")
	}
	dirty, err := dirtyLines(ctx, s, path)
	if err != nil {
		return block("could not read git status: " + err.Error())
	}

	// Fetch only now that identity is trusted. Fetch updates
	// remote-tracking refs only; working files are never touched.
	_, fetchErr := s.Git.Run(ctx, gitx.Options{
		Dir: path, Timeout: fetchTimeout, Stall: fetchStall,
	}, "fetch", "--progress", "origin")
	fetched := fetchErr == nil
	head := s.headSHA(ctx, path)
	upstream := s.upstreamSHA(ctx, path)
	ahead, behind := 0, 0
	hasCounts := false
	if upstream != "" {
		if out, err := s.git(ctx, path, gitTimeout,
			"rev-list", "--left-right", "--count", "HEAD...@{u}"); err == nil {
			fields := strings.Fields(out)
			if len(fields) == 2 {
				ahead, _ = strconv.Atoi(fields[0])
				behind, _ = strconv.Atoi(fields[1])
				hasCounts = true
			}
		}
	}
	if !fetched && upstream != "" {
		return block("could not reach GitHub (fetch failed), so the real state is unknown: " +
			fetchErr.Error() + ". What to do: check your internet connection, then scan again")
	}
	if naming := newFileErrors(path, dirty); len(naming) > 0 {
		return block(naming...)
	}

	base := &Action{
		Name: name, Path: path, Selected: true,
		Gist:             &Gist{ID: gistID},
		ExpectedHead:     head,
		ExpectedUpstream: upstream,
		ExpectedDirty:    dirty,
	}
	if hasCounts && behind > 0 {
		if len(dirty) > 0 || ahead > 0 {
			return block("changed both here and on GitHub; resolve it first, nothing was overwritten. " +
				"What to do: compare this folder with the gist on GitHub, keep the version you want, then scan again")
		}
		base.Kind = ActionPull
		base.Detail = []string{plural(behind, "update", "updates") + " on GitHub"}
		return classifyResult{action: base}
	}
	if len(dirty) > 0 {
		if s.isWhitespaceOnly(ctx, path, dirty) {
			note := name + ": only whitespace/line-ending changes; left uncommitted (no junk commit)"
			if ahead > 0 {
				if hits := s.scanUnpushed(ctx, path); len(hits) > 0 {
					return block("unpushed commits contain possible secret file(s): " +
						strings.Join(dedupeSorted(hits), ", "))
				}
				base.Kind = ActionPush
				base.Detail = []string{plural(ahead, "commit", "commits") + " not pushed yet"}
				return classifyResult{action: base, note: note}
			}
			return classifyResult{note: note}
		}
		if hits := scanTreeForSecrets(path); len(hits) > 0 {
			return block("refusing to publish possible secret file(s): " +
				strings.Join(dedupeSorted(hits), ", ") + ". Remove them first")
		}
		if ahead > 0 {
			if hits := s.scanUnpushed(ctx, path); len(hits) > 0 {
				return block("unpushed commits contain possible secret file(s): " +
					strings.Join(dedupeSorted(hits), ", "))
			}
		}
		base.Kind = ActionCommitPush
		base.CommitMessage = "auto update: " + time.Now().Format("2006-01-02 15:04")
		base.Detail = DescribeDirty(dirty)
		base.Detail = append(base.Detail, "commit message: "+base.CommitMessage)
		if ahead > 0 {
			base.Detail = append(base.Detail,
				fmt.Sprintf("plus %s earlier not pushed yet", plural(ahead, "commit", "commits")))
		}
		return classifyResult{action: base}
	}
	if ahead > 0 {
		if hits := s.scanUnpushed(ctx, path); len(hits) > 0 {
			return block("unpushed commits contain possible secret file(s): " +
				strings.Join(dedupeSorted(hits), ", "))
		}
		base.Kind = ActionPush
		base.Detail = []string{plural(ahead, "commit", "commits") + " not pushed yet"}
		return classifyResult{action: base}
	}
	if upstream == "" {
		if s.commitCount(ctx, path) == 0 {
			return block("no commits and no upstream; clone it again or set the remote")
		}
		if !fetched {
			return block("could not reach GitHub (fetch failed), so the real state is unknown: " +
				fetchErr.Error() + ". What to do: check your internet connection, then scan again")
		}
		base.Kind = ActionPush
		base.Detail = []string{"commits exist but were never pushed (no upstream)"}
		return classifyResult{action: base}
	}
	return classifyResult{upToDat: true}
}

// Scan classifies everything in root. The GitHub list and the local
// folders are checked in parallel; a GitHub failure never fails the
// scan, it marks GitHub-dependent checks unknown.
func (s *Service) Scan(ctx context.Context, root string, opts ScanOptions) *Scan {
	step := func(text string) {
		if opts.OnStep != nil {
			opts.OnStep(text)
		}
	}
	result := &Scan{Root: root}

	type ghResult struct {
		account string
		gists   []*Gist
		err     error
	}
	ghCh := make(chan ghResult, 1)
	step("Asking GitHub which gists your account owns (public and secret)")
	go func() {
		if s.Source == nil {
			ghCh <- ghResult{err: fmt.Errorf("GitHub was not checked in this run")}
			return
		}
		account, gists, err := s.Source(ctx)
		ghCh <- ghResult{account, gists, err}
	}()

	step("Looking at the gist folders on this computer")
	// Symlink/junction folders are reported, never followed for writes.
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if info, err := e.Info(); err == nil &&
				info.Mode()&os.ModeSymlink != 0 {
				result.Blocked = append(result.Blocked, Blocked{e.Name(), []string{
					"this is a symlink/junction folder; gist-sync does not follow it for writes. " +
						"What to do: use the real folder as root, or replace the link with the folder itself"}})
			}
		}
	}
	var linked, unlinked []string
	for _, path := range ChildFolders(root) {
		if isGitFolder(path) {
			linked = append(linked, path)
		} else {
			unlinked = append(unlinked, path)
		}
	}
	byID := map[string][]string{}
	for _, path := range linked {
		if id := s.GistRemoteID(ctx, path); id != "" {
			byID[id] = append(byID[id], filepath.Base(path))
		}
	}
	duplicates := map[string][]string{}
	for id, names := range byID {
		if len(names) > 1 {
			sort.Strings(names)
			duplicates[id] = names
		}
	}
	presentIDs := map[string]bool{}
	for id := range byID {
		presentIDs[id] = true
	}

	gh := <-ghCh
	var gistIDs map[string]bool
	if gh.err != nil {
		result.GitHubOK = false
		result.GitHubErr = gh.err.Error()
		// The report warning covers this; no duplicate note.
	} else {
		result.GitHubOK = true
		result.Account = gh.account
		result.Gists = gh.gists
		for _, g := range gh.gists {
			if g.Truncated {
				result.Notes = append(result.Notes,
					"GitHub truncated the file list of one gist (very many files); its folder name is a best-effort fallback")
				break
			}
		}
		gistIDs = map[string]bool{}
		for _, g := range gh.gists {
			gistIDs[g.ID] = true
		}
	}

	step("Checking each folder for local changes, updates on GitHub and problems (fetch only; nothing changes)")
	var targets []string
	for _, path := range linked {
		if opts.OnlyName == "" || filepath.Base(path) == opts.OnlyName {
			targets = append(targets, path)
		}
	}
	classified := make([]classifyResult, len(targets))
	sem := make(chan struct{}, maxScanWorkers)
	var wg sync.WaitGroup
	for i, path := range targets {
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			classified[i] = s.classifyLinked(ctx, path, gistIDs, duplicates)
		}(i, path)
	}
	wg.Wait()
	for i, r := range classified {
		if r.action != nil {
			result.Actions = append(result.Actions, r.action)
		}
		if r.blocked != nil {
			result.Blocked = append(result.Blocked, *r.blocked)
		}
		if r.note != "" {
			result.Notes = append(result.Notes, r.note)
		}
		if r.upToDat {
			result.UpToDate = append(result.UpToDate, filepath.Base(targets[i]))
		}
	}

	// Interrupted creates / relinks: leftovers are never ignored.
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			path := filepath.Join(root, name)
			switch {
			case strings.HasPrefix(name, RelinkPrefix):
				result.Blocked = append(result.Blocked, Blocked{name, []string{
					"leftover staging folder from an interrupted relink; inspect it and delete it yourself, it is never removed automatically"}})
			case strings.HasPrefix(name, TmpPrefix):
				original := strings.TrimPrefix(name, TmpPrefix)
				marker := filepath.Join(path, MarkerName)
				if _, err := os.Stat(marker); err != nil {
					result.Blocked = append(result.Blocked, Blocked{name, []string{
						"leftover folder without a gist-sync marker; inspect and move or delete it yourself, it is never removed automatically"}})
				} else if _, err := os.Stat(filepath.Join(root, original)); err == nil {
					result.Blocked = append(result.Blocked, Blocked{name, []string{
						fmt.Sprintf("leftover from an interrupted create, but %s/ also exists; compare them and remove the leftover yourself", original)}})
				} else if opts.OnlyName == "" {
					result.Actions = append(result.Actions, &Action{
						Kind: ActionRestore, Name: original, Selected: true,
						Path: path, TargetName: original,
						Detail: []string{fmt.Sprintf("interrupted create left your files in %s/", name)},
					})
				}
			}
		}
	}

	// Missing gists: clone, or relink a matching unlinked folder.
	handledUnlinked := map[string]bool{}
	if result.GitHubOK && opts.OnlyName == "" {
		taken := map[string]bool{}
		for _, path := range ChildFolders(root) {
			taken[strings.ToLower(filepath.Base(path))] = true
		}
		unlinkedByName := map[string]string{}
		for _, path := range unlinked {
			unlinkedByName[filepath.Base(path)] = path
		}
		for _, gist := range result.Gists {
			if presentIDs[gist.ID] {
				continue
			}
			wanted := FolderNameForGist(gist)
			if folder, ok := unlinkedByName[wanted]; ok {
				handledUnlinked[folder] = true
				inspected := InspectFolder(folder)
				detail := []string{"folder exists but is not linked to its gist (a create or clone was interrupted)"}
				localFiles := map[string]bool{}
				for _, f := range inspected.Files {
					localFiles[filepath.Base(f)] = true
				}
				same := len(localFiles) == len(gist.Files)
				if same {
					for _, f := range gist.Files {
						if !localFiles[f] {
							same = false
						}
					}
				}
				if !same {
					detail = append(detail,
						"local files differ from GitHub; relinking keeps your local files and the difference shows up as local changes afterwards")
				}
				result.Actions = append(result.Actions, &Action{
					Kind: ActionRelink, Name: wanted, Selected: true,
					Path: folder, Gist: gist, Detail: detail,
					Snapshot: SnapshotFolder(folder),
				})
				continue
			}
			target := SafeFolderName(gist, taken)
			taken[strings.ToLower(target)] = true
			detail := []string{fmt.Sprintf("missing locally (%s gist)", gist.Visibility())}
			if target != wanted {
				detail = append(detail, fmt.Sprintf(
					"folder name %q is taken or unsafe on this system, using %q instead",
					wanted, target))
			}
			if len(filepath.Join(root, target)) > 200 {
				detail = append(detail,
					"warning: this path is very long; Windows programs may struggle with it. A shorter root path works better")
			}
			result.Actions = append(result.Actions, &Action{
				Kind: ActionClone, Name: target, Selected: true,
				Gist: gist, TargetName: target, Detail: detail,
			})
		}
	}

	// New folders and loose files.
	if opts.IncludeNew && opts.OnlyName == "" {
		for _, path := range unlinked {
			if handledUnlinked[path] {
				continue
			}
			inspected := InspectFolder(path)
			if inspected.Valid() {
				result.Actions = append(result.Actions, &Action{
					Kind: ActionCreate, Name: filepath.Base(path), Selected: true,
					Path: path, Snapshot: SnapshotFolder(path),
					Detail: []string{fmt.Sprintf("new %s gist folder, not created yet", inspected.LanguageLabel())},
				})
			} else {
				result.Blocked = append(result.Blocked,
					Blocked{filepath.Base(path), inspected.Errors})
			}
		}
		for _, path := range LooseRootFiles(root) {
			result.Blocked = append(result.Blocked, Blocked{filepath.Base(path), []string{
				"file is directly in the root; move it into its own folder inside the root"}})
		}
	}

	// Folders differing only by case collide on Windows/macOS.
	{
		byFold := map[string][]string{}
		for _, path := range ChildFolders(root) {
			name := filepath.Base(path)
			byFold[strings.ToLower(name)] = append(byFold[strings.ToLower(name)], name)
		}
		dupNames := map[string]bool{}
		for _, names := range byFold {
			if len(names) > 1 {
				for _, n := range names {
					dupNames[n] = true
					result.Blocked = append(result.Blocked, Blocked{n, []string{
						fmt.Sprintf("another folder differs only by letter case (%s); on Windows/macOS these collide. Rename one so the names differ by more than case",
							strings.Join(names, ", "))}})
				}
			}
		}
		if len(dupNames) > 0 {
			var kept []*Action
			for _, a := range result.Actions {
				if !dupNames[a.Name] {
					kept = append(kept, a)
				}
			}
			result.Actions = kept
			var keptUp []string
			for _, n := range result.UpToDate {
				if !dupNames[n] {
					keptUp = append(keptUp, n)
				}
			}
			result.UpToDate = keptUp
		}
	}
	{
		merged := map[string]*Blocked{}
		var order []string
		for _, b := range result.Blocked {
			if existing, ok := merged[b.Name]; ok {
				existing.Reasons = append(existing.Reasons, b.Reasons...)
			} else {
				copy := b
				merged[b.Name] = &copy
				order = append(order, b.Name)
			}
		}
		result.Blocked = nil
		for _, name := range order {
			result.Blocked = append(result.Blocked, *merged[name])
		}
	}
	sort.Slice(result.Actions, func(i, j int) bool {
		return strings.ToLower(result.Actions[i].Name) < strings.ToLower(result.Actions[j].Name)
	})
	sort.Slice(result.Blocked, func(i, j int) bool {
		return strings.ToLower(result.Blocked[i].Name) < strings.ToLower(result.Blocked[j].Name)
	})
	sort.Slice(result.UpToDate, func(i, j int) bool {
		return strings.ToLower(result.UpToDate[i]) < strings.ToLower(result.UpToDate[j])
	})
	step("Building the report")
	return result
}
