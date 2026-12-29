package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

// ExecuteOptions controls one plan execution.
type ExecuteOptions struct {
	// OnResult streams each outcome as it happens.
	OnResult func(Result)
	// CreatePrompt fills CreateSecret/CreateDesc/CreateAsked for a
	// create action before it runs. Nil means choices must already
	// be set on the action.
	CreatePrompt func(a *Action) error
}

// ExecutePlan rechecks, runs and verifies each selected action in
// order. Cancellation stops new items; unfinished ones are reported,
// never silently dropped. No rollback ever.
func (s *Service) ExecutePlan(ctx context.Context, root string, actions []*Action, opts ExecuteOptions) []Result {
	var results []Result
	emit := func(r Result) {
		results = append(results, r)
		if opts.OnResult != nil {
			opts.OnResult(r)
		}
	}
	for _, action := range actions {
		if !action.Selected {
			emit(Result{action.Name, action.Kind, "skipped", "skipped by you"})
			continue
		}
		if ctx.Err() != nil {
			emit(Result{action.Name, action.Kind, "skipped",
				"not started (you stopped the run); nothing was changed for this item"})
			continue
		}
		if action.Kind == ActionCreate && !action.CreateAsked && opts.CreatePrompt != nil {
			if err := opts.CreatePrompt(action); err != nil {
				emit(Result{action.Name, action.Kind, "skipped", err.Error()})
				continue
			}
		}
		if !s.recheck(ctx, root, action) {
			emit(Result{action.Name, action.Kind, "failed",
				"changed since you approved the plan; skipped, run again to get a fresh plan"})
			continue
		}
		msg, err := s.execute(ctx, root, action)
		if err != nil {
			emit(Result{action.Name, action.Kind, "failed", err.Error()})
			continue
		}
		if !s.verify(ctx, root, action) {
			emit(Result{action.Name, action.Kind, "failed",
				"ran, but verification did not pass; check it manually before trusting this result"})
			continue
		}
		if msg == "" {
			msg = "done and verified"
		}
		emit(Result{action.Name, action.Kind, "ok", msg})
	}
	return results
}

// recheck: the world must still match the approved plan.
func (s *Service) recheck(ctx context.Context, root string, a *Action) bool {
	switch a.Kind {
	case ActionClone:
		target := filepath.Join(root, a.TargetName)
		_, err := os.Lstat(target)
		return os.IsNotExist(err)
	case ActionCreate, ActionRelink:
		if !isDir(a.Path) || isGitFolder(a.Path) {
			return false
		}
		return snapshotsEqual(SnapshotFolder(a.Path), a.Snapshot)
	case ActionRestore:
		if _, err := os.Stat(filepath.Join(a.Path, MarkerName)); err != nil {
			return false
		}
		_, err := os.Lstat(filepath.Join(root, a.TargetName))
		return isDir(a.Path) && os.IsNotExist(err)
	}
	// Linked actions: fresh fetch, then compare everything approved.
	if _, err := s.Git.Run(ctx, gitx.Options{
		Dir: a.Path, Timeout: fetchTimeout, Stall: fetchStall,
	}, "fetch", "--progress", "origin"); err != nil {
		return false
	}
	dirty, err := dirtyLines(ctx, s, a.Path)
	if err != nil {
		return false
	}
	return strings.Join(dirty, "\n") == strings.Join(a.ExpectedDirty, "\n") &&
		s.headSHA(ctx, a.Path) == a.ExpectedHead &&
		s.upstreamSHA(ctx, a.Path) == a.ExpectedUpstream
}

func (s *Service) verify(ctx context.Context, root string, a *Action) bool {
	switch a.Kind {
	case ActionClone, ActionRelink, ActionCreate:
		return a.Path != "" && a.Gist != nil &&
			s.GistRemoteID(ctx, a.Path) == a.Gist.ID
	case ActionRestore:
		return isDir(filepath.Join(root, a.TargetName))
	case ActionPull:
		s.Git.Run(ctx, gitx.Options{Dir: a.Path, Timeout: fetchTimeout, Stall: fetchStall},
			"fetch", "--progress", "origin")
		dirty, err := dirtyLines(ctx, s, a.Path)
		return err == nil && len(dirty) == 0 &&
			s.headSHA(ctx, a.Path) == s.upstreamSHA(ctx, a.Path) &&
			s.headSHA(ctx, a.Path) != ""
	default: // push / commit-push: nothing left ahead of upstream
		s.Git.Run(ctx, gitx.Options{Dir: a.Path, Timeout: fetchTimeout, Stall: fetchStall},
			"fetch", "--progress", "origin")
		out, err := s.git(ctx, a.Path, gitTimeout, "rev-list", "--count", "@{u}..HEAD")
		return err == nil && strings.TrimSpace(out) == "0"
	}
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *Service) cloneGist(ctx context.Context, id, target string) error {
	_, err := s.Git.Run(ctx, gitx.Options{
		Timeout: 10 * time.Minute, Stall: 120 * time.Second,
	}, "clone", "--progress", s.cloneURL(id), target)
	return err
}

func (s *Service) execute(ctx context.Context, root string, a *Action) (string, error) {
	switch a.Kind {
	case ActionClone:
		target := filepath.Join(root, a.TargetName)
		a.Path = target
		if _, err := os.Lstat(target); err == nil {
			return "", fmt.Errorf("target appeared since the scan; skipped, nothing overwritten")
		}
		if err := s.cloneGist(ctx, a.Gist.ID, target); err != nil {
			os.RemoveAll(target)
			return "", fmt.Errorf("clone failed: %w", err)
		}
		return "cloned and verified", nil

	case ActionRestore:
		target := filepath.Join(root, a.TargetName)
		if err := os.Rename(a.Path, target); err != nil {
			return "", fmt.Errorf("could not restore folder: %w", err)
		}
		os.Remove(filepath.Join(target, MarkerName))
		a.Path = target
		return "folder restored", nil

	case ActionRelink:
		staging := filepath.Join(root, RelinkPrefix+a.Gist.ID[:8])
		if _, err := os.Lstat(staging); err == nil {
			return "", fmt.Errorf("staging folder %s already exists; inspect and delete it yourself, then try again", filepath.Base(staging))
		}
		if err := s.cloneGist(ctx, a.Gist.ID, staging); err != nil {
			os.RemoveAll(staging)
			return "", fmt.Errorf("relink clone failed: %w", err)
		}
		if err := os.Rename(filepath.Join(staging, ".git"), filepath.Join(a.Path, ".git")); err != nil {
			os.RemoveAll(staging)
			return "", fmt.Errorf("could not relink: %w", err)
		}
		os.RemoveAll(staging)
		return "relinked and verified; your local files were kept", nil

	case ActionCreate:
		return s.executeCreate(ctx, root, a)

	case ActionPull:
		if _, err := s.Git.Run(ctx, gitx.Options{
			Dir: a.Path, Timeout: 10 * time.Minute, Stall: 90 * time.Second,
		}, "pull", "--ff-only", "--progress"); err != nil {
			return "", fmt.Errorf("pull failed: %w", err)
		}
		return "pulled and verified", nil

	case ActionPush, ActionCommitPush:
		if a.Kind == ActionCommitPush {
			addArgs := []string{"add", "-A"}
			if len(a.CommitFiles) > 0 {
				addArgs = append([]string{"add", "-A", "--"}, a.CommitFiles...)
			}
			if _, err := s.git(ctx, a.Path, gitTimeout, addArgs...); err != nil {
				return "", fmt.Errorf("git add failed: %w", err)
			}
			if _, err := s.git(ctx, a.Path, gitTimeout, "diff", "--cached", "--quiet"); err != nil {
				message := a.CommitMessage
				if message == "" {
					message = "auto update: " + time.Now().Format("2006-01-02 15:04")
				}
				if _, err := s.git(ctx, a.Path, gitTimeout, "commit", "-m", message); err != nil {
					if strings.Contains(err.Error(), "unable to auto-detect email") ||
						strings.Contains(err.Error(), "empty ident") ||
						strings.Contains(err.Error(), "Please tell me who you are") {
						return "", fmt.Errorf("commit failed: git does not know who you are. Run once: " +
							"git config --global user.name \"Your Name\" and " +
							"git config --global user.email \"you@example.com\" " +
							"(use the email on your GitHub account, or your GitHub noreply address), then try again")
					}
					return "", fmt.Errorf("commit failed: %w", err)
				}
			}
		}
		args := []string{"push", "--progress"}
		if a.ExpectedUpstream == "" {
			args = []string{"push", "--progress", "-u", "origin", "HEAD"}
		}
		if _, err := s.Git.Run(ctx, gitx.Options{
			Dir: a.Path, Timeout: 10 * time.Minute, Stall: 90 * time.Second,
		}, args...); err != nil {
			return "", fmt.Errorf("push failed (your commit is kept locally and will be offered again): %w", err)
		}
		return "pushed and verified", nil
	}
	return "", fmt.Errorf("unknown action %s", a.Kind)
}

// executeCreate: move the folder aside, create the gist via the API,
// clone it back under the same name. On failure the original folder
// is restored; if the gist was created but the clone failed, the next
// scan offers a relink instead of leaving the folder stuck.
func (s *Service) executeCreate(ctx context.Context, root string, a *Action) (string, error) {
	folder := a.Path
	if filepath.Dir(folder) != root {
		return "", fmt.Errorf("a new gist folder must be directly inside the root folder")
	}
	if isGitFolder(folder) {
		return "", fmt.Errorf("already linked to a gist")
	}
	inspected := InspectFolder(folder)
	if !inspected.Valid() {
		return "", fmt.Errorf("invalid gist folder: %s", strings.Join(inspected.Errors, "; "))
	}
	if hits := ScanForSecrets(inspected.Files); len(hits) > 0 {
		return "", fmt.Errorf("refusing to publish possible secret file(s): %s. Remove them first",
			strings.Join(hits, ", "))
	}
	if s.APISource == nil {
		return "", fmt.Errorf("GitHub API is not available in this run")
	}

	movedAside := filepath.Join(root, TmpPrefix+filepath.Base(folder))
	if _, err := os.Lstat(movedAside); err == nil {
		return "", fmt.Errorf("folder %s already exists; move it away first", filepath.Base(movedAside))
	}
	contents := map[string]string{}
	for _, file := range inspected.Files {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("could not read %s: %w", filepath.Base(file), err)
		}
		if !utf8.Valid(data) {
			return "", fmt.Errorf("%s is not valid UTF-8 text, so it cannot be published as a gist file; convert it to UTF-8 first", filepath.Base(file))
		}
		contents[filepath.Base(file)] = string(data)
	}
	if err := os.Rename(folder, movedAside); err != nil {
		return "", fmt.Errorf("could not move the folder aside: %w", err)
	}
	moveBack := func() {
		os.Remove(filepath.Join(movedAside, MarkerName))
		os.Rename(movedAside, folder)
	}
	if err := os.WriteFile(filepath.Join(movedAside, MarkerName), []byte("gist-sync\n"), 0o644); err != nil {
		moveBack()
		return "", fmt.Errorf("could not mark the moved folder: %w", err)
	}

	api, cleanup, err := s.APISource(ctx)
	if err != nil {
		moveBack()
		return "", err
	}
	gist, err := api.CreateGist(ctx, a.CreateDesc, !a.CreateSecret, contents)
	cleanup()
	if err != nil {
		moveBack()
		return "", fmt.Errorf("could not create gist: %w", err)
	}
	a.Gist = gist
	if err := s.cloneGist(ctx, gist.ID, folder); err != nil {
		os.RemoveAll(folder)
		moveBack()
		return "", fmt.Errorf("created on GitHub (%s), but the clone back failed: %v. "+
			"Your files are restored locally; scan again and choose the relink action to connect this folder to its gist",
			gist.HTMLURL, err)
	}
	for name := range contents {
		if _, err := os.Stat(filepath.Join(folder, name)); err != nil {
			return "", fmt.Errorf("created on GitHub (%s) and cloned back, but %s is missing in the clone; "+
				"your original folder is kept in %s/ — compare them before deleting anything",
				gist.HTMLURL, name, filepath.Base(movedAside))
		}
	}
	os.RemoveAll(movedAside)
	vis := "public"
	if a.CreateSecret {
		vis = "secret"
	}
	return fmt.Sprintf("created %s gist and verified: %s", vis, gist.HTMLURL), nil
}

// LocalDeleteState reports the local folder linked to a gist and how
// much uncommitted/unpushed work it holds.
func (s *Service) LocalDeleteState(ctx context.Context, root string, gist *Gist) (folder string, dirty, ahead int, exists bool) {
	folder = s.LocalGistMap(ctx, root)[gist.ID]
	if folder == "" {
		return "", 0, 0, false
	}
	if lines, err := dirtyLines(ctx, s, folder); err == nil {
		dirty = len(lines)
	}
	s.Git.Run(ctx, gitx.Options{Dir: folder, Timeout: fetchTimeout, Stall: fetchStall},
		"fetch", "--progress", "origin")
	if out, err := s.git(ctx, folder, gitTimeout, "rev-list", "--count", "@{u}..HEAD"); err == nil {
		fmt.Sscanf(strings.TrimSpace(out), "%d", &ahead)
	}
	return folder, dirty, ahead, true
}

// DeleteGist deletes the gist on GitHub, then removes its local folder
// only when it is that gist's folder. A folder with uncommitted or
// unpushed changes is never removed unless force is true, which the
// caller sets only after an explicit extra confirmation showing that
// state.
func (s *Service) DeleteGist(ctx context.Context, root string, gist *Gist, force bool) (message string, err error) {
	if s.APISource == nil {
		return "", fmt.Errorf("GitHub API is not available in this run")
	}
	folder, dirty, ahead, exists := s.LocalDeleteState(ctx, root, gist)
	if exists && (dirty > 0 || ahead > 0) && !force {
		return "", fmt.Errorf(
			"local folder %s/ has %d uncommitted change(s) and %d unpushed commit(s) that exist nowhere else; nothing was deleted",
			filepath.Base(folder), dirty, ahead)
	}
	api, cleanup, err := s.APISource(ctx)
	if err != nil {
		return "", err
	}
	err = api.DeleteGist(ctx, gist.ID)
	cleanup()
	if err != nil {
		return "", fmt.Errorf("could not delete the gist: %w", err)
	}
	if !exists {
		return "deleted from GitHub; no local folder to remove", nil
	}
	if err := os.RemoveAll(folder); err != nil {
		return "", fmt.Errorf("deleted from GitHub, but the local folder %s could not be removed: %w",
			filepath.Base(folder), err)
	}
	return fmt.Sprintf("deleted from GitHub and removed the local folder %s/", filepath.Base(folder)), nil
}
