package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

// Fixture: a root, a folder of bare "gist" remotes, and a global git
// config rewriting https://gist.github.com/ to those bare repos, so
// origin URLs look like real gist remotes while transport is local.
type fixture struct {
	t       *testing.T
	root    string
	bareDir string
	svc     *Service
	api     *fakeAPI
	env     []string
}

type fakeAPI struct {
	fx       *fixture
	gists    []*Gist
	account  string
	nextID   int
	deleted  []string
	created  []*Gist
	listErr  error
	createFn func(desc string, public bool, files map[string]string) (*Gist, error)
}

func (f *fakeAPI) Account(ctx context.Context) (string, error) {
	return f.account, nil
}
func (f *fakeAPI) ListGists(ctx context.Context) ([]*Gist, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.gists, nil
}
func (f *fakeAPI) CreateGist(ctx context.Context, desc string, public bool, files map[string]string) (*Gist, error) {
	if f.createFn != nil {
		return f.createFn(desc, public, files)
	}
	f.nextID++
	id := fmt.Sprintf("%032x", 0xf000+f.nextID)
	f.fx.makeBare(id, files)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	g := &Gist{ID: id, Description: desc, Public: public,
		Files: names, HTMLURL: "https://gist.github.com/" + id}
	f.gists = append(f.gists, g)
	f.created = append(f.created, g)
	return g, nil
}
func (f *fakeAPI) DeleteGist(ctx context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	var kept []*Gist
	for _, g := range f.gists {
		if g.ID != id {
			kept = append(kept, g)
		}
	}
	f.gists = kept
	return nil
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	fx := &fixture{t: t, root: filepath.Join(base, "gists"),
		bareDir: filepath.Join(base, "bare")}
	os.MkdirAll(fx.root, 0o755)
	os.MkdirAll(fx.bareDir, 0o755)
	cfg := filepath.Join(base, "gitconfig")
	content := "[user]\n\tname = Test\n\temail = test@example.com\n" +
		"[init]\n\tdefaultBranch = main\n" +
		"[core]\n\tautocrlf = false\n" +
		"[url \"" + filepath.ToSlash(fx.bareDir) + "/\"]\n" +
		"\tinsteadOf = https://gist.github.com/\n"
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.env = []string{
		"GIT_CONFIG_GLOBAL=" + cfg,
		"GIT_CONFIG_SYSTEM=" + os.DevNull,
		"HOME=" + base,
	}
	runner := &gitx.Runner{Bin: "git", ExtraEnv: fx.env}
	fx.api = &fakeAPI{fx: fx, account: "tester"}
	fx.svc = &Service{
		Git: runner,
		Source: func(ctx context.Context) (string, []*Gist, error) {
			gists, err := fx.api.ListGists(ctx)
			return fx.api.account, gists, err
		},
		APISource: func(ctx context.Context) (API, func(), error) {
			return fx.api, func() {}, nil
		},
		CloneURL: func(id string) string {
			return "https://gist.github.com/" + id + ".git"
		},
	}
	return fx
}

func (fx *fixture) git(dir string, args ...string) string {
	fx.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), fx.env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		fx.t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeBare creates a bare gist remote with one commit of files.
func (fx *fixture) makeBare(id string, files map[string]string) {
	fx.t.Helper()
	bare := filepath.Join(fx.bareDir, id+".git")
	fx.git(fx.bareDir, "init", "--bare", "-b", "main", bare)
	seed := filepath.Join(fx.t.TempDir(), "seed")
	fx.git(fx.bareDir, "clone", bare, seed)
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(seed, name), []byte(content), 0o644); err != nil {
			fx.t.Fatal(err)
		}
	}
	fx.git(seed, "add", "-A")
	fx.git(seed, "commit", "-m", "seed")
	fx.git(seed, "push", "origin", "HEAD:main")
}

// addGist registers a gist on the fake API and creates its bare remote.
func (fx *fixture) addGist(id string, public bool, files map[string]string) *Gist {
	fx.makeBare(id, files)
	var names []string
	for name := range files {
		names = append(names, name)
	}
	g := &Gist{ID: id, Public: public, Files: names,
		HTMLURL: "https://gist.github.com/" + id}
	fx.api.gists = append(fx.api.gists, g)
	return g
}

// cloneLocal clones a gist into root/<folder> like a real clone.
func (fx *fixture) cloneLocal(id, folder string) string {
	fx.t.Helper()
	target := filepath.Join(fx.root, folder)
	fx.git(fx.root, "clone", "https://gist.github.com/"+id+".git", target)
	return target
}

// pushWebsiteEdit commits to the bare remote from a seed clone.
func (fx *fixture) pushWebsiteEdit(id, file, content string) {
	fx.t.Helper()
	seed := filepath.Join(fx.t.TempDir(), "web")
	fx.git(fx.bareDir, "clone", filepath.Join(fx.bareDir, id+".git"), seed)
	os.WriteFile(filepath.Join(seed, file), []byte(content), 0o644)
	fx.git(seed, "add", "-A")
	fx.git(seed, "commit", "-m", "website edit")
	fx.git(seed, "push")
}

func (fx *fixture) scan(includeNew bool) *Scan {
	return fx.svc.Scan(context.Background(), fx.root,
		ScanOptions{IncludeNew: includeNew})
}

func findAction(scan *Scan, name string) *Action {
	for _, a := range scan.Actions {
		if a.Name == name {
			return a
		}
	}
	return nil
}

func findBlocked(scan *Scan, name string) *Blocked {
	for i := range scan.Blocked {
		if scan.Blocked[i].Name == name {
			return &scan.Blocked[i]
		}
	}
	return nil
}

const (
	idA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	idB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	idC = "cccccccccccccccccccccccccccccccc"
)

func TestScanUpToDateAndCommitPush(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"useful-links-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "useful-links")

	scan := fx.scan(true)
	if len(scan.UpToDate) != 1 || len(scan.Actions) != 0 {
		t.Fatalf("want up to date, got %+v", scan)
	}

	os.WriteFile(filepath.Join(folder, "useful-links-fa.md"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(folder, "useful-links-en.md"), []byte("english\n"), 0o644)
	scan = fx.scan(true)
	a := findAction(scan, "useful-links")
	if a == nil || a.Kind != ActionCommitPush {
		t.Fatalf("want commit-push, got %+v", scan.Actions)
	}
	joined := strings.Join(a.Detail, " ")
	if !strings.Contains(joined, "changed: useful-links-fa.md") ||
		!strings.Contains(joined, "new file: useful-links-en.md") {
		t.Fatalf("detail missing changes: %v", a.Detail)
	}

	results := fx.svc.ExecutePlan(context.Background(), fx.root,
		scan.Actions, ExecuteOptions{})
	if len(results) != 1 || results[0].Status != "ok" {
		t.Fatalf("execute: %+v", results)
	}
	// Bare remote now has both files.
	out := fx.git(fx.bareDir, "--git-dir="+filepath.Join(fx.bareDir, idA+".git"),
		"ls-tree", "--name-only", "main")
	if !strings.Contains(out, "useful-links-en.md") {
		t.Fatalf("en file not pushed: %s", out)
	}
	if scan := fx.scan(true); len(scan.UpToDate) != 1 {
		t.Fatalf("after push want up to date: %+v", scan)
	}
}

func TestScanPullAndDiverged(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"notes-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "notes")
	fx.pushWebsiteEdit(idA, "notes-fa.md", "website\n")

	scan := fx.scan(false)
	a := findAction(scan, "notes")
	if a == nil || a.Kind != ActionPull {
		t.Fatalf("want pull, got %+v blocked %+v", scan.Actions, scan.Blocked)
	}
	results := fx.svc.ExecutePlan(context.Background(), fx.root, scan.Actions, ExecuteOptions{})
	if results[0].Status != "ok" {
		t.Fatalf("pull: %+v", results)
	}
	data, _ := os.ReadFile(filepath.Join(folder, "notes-fa.md"))
	if string(data) != "website\n" {
		t.Fatalf("file = %q", data)
	}

	// Diverged: local dirty + website edit.
	os.WriteFile(filepath.Join(folder, "notes-fa.md"), []byte("local\n"), 0o644)
	fx.pushWebsiteEdit(idA, "notes-fa.md", "website2\n")
	scan = fx.scan(false)
	b := findBlocked(scan, "notes")
	if b == nil || !strings.Contains(strings.Join(b.Reasons, " "), "changed both") {
		t.Fatalf("want diverged blocked, got %+v", scan.Blocked)
	}
}

func TestScanBlockedStates(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "x\n"})
	fx.cloneLocal(idA, "a")
	fx.cloneLocal(idA, "a-copy") // duplicate
	// Orphan: local clone whose gist is not in the API list.
	fx.makeBare(idB, map[string]string{"b-fa.md": "x\n"})
	fx.cloneLocal(idB, "b")
	// Non-gist repo.
	other := filepath.Join(fx.root, "other")
	os.MkdirAll(other, 0o755)
	fx.git(other, "init", "-b", "main")
	fx.git(other, "remote", "add", "origin", "https://github.com/tester/other.git")
	// Loose file + invalid new folder.
	os.WriteFile(filepath.Join(fx.root, "loose.md"), []byte("x"), 0o644)
	bad := filepath.Join(fx.root, "Bad_Name")
	os.MkdirAll(bad, 0o755)
	os.WriteFile(filepath.Join(bad, "wrong.md"), []byte("x"), 0o644)

	scan := fx.scan(true)
	for name, want := range map[string]string{
		"a": "same gist", "a-copy": "same gist",
		"b": "no longer exists", "other": "not an https://gist.github.com",
		"loose.md": "directly in the root", "Bad_Name": "lowercase",
	} {
		b := findBlocked(scan, name)
		if b == nil || !strings.Contains(strings.Join(b.Reasons, " "), want) {
			t.Errorf("%s: want blocked containing %q, got %+v", name, want, b)
		}
	}
}

func TestScanDetachedMergeHookNamingSecretWhitespace(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "a")

	// Whitespace-only: note, no action.
	os.WriteFile(filepath.Join(folder, "a-fa.md"), []byte("one   \n"), 0o644)
	scan := fx.scan(false)
	if len(scan.Actions) != 0 || len(scan.Notes) == 0 ||
		!strings.Contains(scan.Notes[0], "whitespace") {
		t.Fatalf("whitespace: %+v notes %v", scan.Actions, scan.Notes)
	}
	fx.git(folder, "checkout", "--", ".")

	// Naming error on new file.
	os.WriteFile(filepath.Join(folder, "random.md"), []byte("x"), 0o644)
	scan = fx.scan(false)
	if b := findBlocked(scan, "a"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "should be named a-fa.md") {
		t.Fatalf("naming: %+v", scan.Blocked)
	}
	os.Remove(filepath.Join(folder, "random.md"))

	// Secret content in the language file.
	os.WriteFile(filepath.Join(folder, "a-fa.md"),
		[]byte("token ghp_1234567890abcdefghijklmnopqrstuv\n"), 0o644)
	scan = fx.scan(false)
	if b := findBlocked(scan, "a"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "secret") {
		t.Fatalf("secret: %+v", scan.Blocked)
	}
	fx.git(folder, "checkout", "--", ".")

	// Custom hook.
	hook := filepath.Join(folder, ".git", "hooks", "pre-commit")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scan = fx.scan(false)
	if b := findBlocked(scan, "a"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "custom git hook") {
		t.Fatalf("hook: blocked=%+v actions=%v up=%v notes=%v", scan.Blocked, scan.Actions, scan.UpToDate, scan.Notes)
	}
	os.Remove(hook)

	// Merge in progress.
	os.WriteFile(filepath.Join(folder, ".git", "MERGE_HEAD"),
		[]byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0o644)
	scan = fx.scan(false)
	if b := findBlocked(scan, "a"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "merge is in progress") {
		t.Fatalf("merge: %+v", scan.Blocked)
	}
	os.Remove(filepath.Join(folder, ".git", "MERGE_HEAD"))

	// Detached HEAD.
	head := fx.git(folder, "rev-parse", "HEAD")
	fx.git(folder, "checkout", head)
	scan = fx.scan(false)
	if b := findBlocked(scan, "a"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "detached HEAD") {
		t.Fatalf("detached: %+v", scan.Blocked)
	}
}

func TestScanOfflineUnknownAndGitHubDown(t *testing.T) {
	fx := newFixture(t)
	// Gist in API list, local clone, but bare remote missing -> fetch fails.
	fx.makeBare(idA, map[string]string{"a-fa.md": "x\n"})
	fx.cloneLocal(idA, "a")
	fx.api.gists = append(fx.api.gists,
		&Gist{ID: idA, Public: true, Files: []string{"a-fa.md"}})
	os.RemoveAll(filepath.Join(fx.bareDir, idA+".git"))

	scan := fx.scan(false)
	b := findBlocked(scan, "a")
	if b == nil || !strings.Contains(strings.Join(b.Reasons, " "), "unknown") {
		t.Fatalf("offline want unknown blocked, got %+v uptodate %v", scan.Blocked, scan.UpToDate)
	}

	// GitHub list down: scan still works, GitHubOK false.
	fx.api.listErr = fmt.Errorf("network down")
	scan = fx.scan(false)
	if scan.GitHubOK || scan.GitHubErr == "" {
		t.Fatalf("want GitHubOK false: %+v", scan)
	}
}

func TestCloneMissingCollisionAndExecute(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, false, map[string]string{"useful-links-fa.md": "x\n"})
	// Folder name taken by an unrelated valid new folder? That would
	// relink. Use a taken name via a different gist clone instead:
	fx.addGist(idB, true, map[string]string{"useful-links-en.md": "y\n"})
	fx.cloneLocal(idB, "useful-links")

	scan := fx.scan(false)
	a := findAction(scan, "useful-links-"+idA[:8])
	if a == nil || a.Kind != ActionClone {
		t.Fatalf("want collision clone action, got %+v", scan.Actions)
	}
	results := fx.svc.ExecutePlan(context.Background(), fx.root, scan.Actions, ExecuteOptions{})
	for _, r := range results {
		if r.Status != "ok" {
			t.Fatalf("clone execute: %+v", results)
		}
	}
	if _, err := os.Stat(filepath.Join(fx.root, "useful-links-"+idA[:8], "useful-links-fa.md")); err != nil {
		t.Fatal(err)
	}
}

func TestCreatePublicAndSecret(t *testing.T) {
	fx := newFixture(t)
	for _, tc := range []struct {
		folder string
		secret bool
	}{
		{"pub-notes", false},
		{"sec-notes", true},
	} {
		dir := filepath.Join(fx.root, tc.folder)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, tc.folder+"-fa.md"), []byte("hello\n"), 0o644)
		scan := fx.scan(true)
		a := findAction(scan, tc.folder)
		if a == nil || a.Kind != ActionCreate {
			t.Fatalf("%s: want create action %+v", tc.folder, scan.Actions)
		}
		a.CreateAsked, a.CreateSecret, a.CreateDesc = true, tc.secret, "desc"
		results := fx.svc.ExecutePlan(context.Background(), fx.root,
			[]*Action{a}, ExecuteOptions{})
		if results[0].Status != "ok" {
			t.Fatalf("%s create: %+v", tc.folder, results)
		}
		if !isGitFolder(dir) {
			t.Fatalf("%s not linked after create", tc.folder)
		}
		created := fx.api.created[len(fx.api.created)-1]
		if created.Public == tc.secret {
			t.Fatalf("%s visibility wrong: public=%v secret=%v", tc.folder, created.Public, tc.secret)
		}
	}
}

func TestRelinkAndRestore(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"notes-fa.md": "remote\n"})
	// Unlinked folder with same name, local edit kept.
	dir := filepath.Join(fx.root, "notes")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "notes-fa.md"), []byte("local edit\n"), 0o644)
	// Interrupted create leftover with marker.
	tmp := filepath.Join(fx.root, TmpPrefix+"draft")
	os.MkdirAll(tmp, 0o755)
	os.WriteFile(filepath.Join(tmp, "draft-fa.md"), []byte("draft\n"), 0o644)
	os.WriteFile(filepath.Join(tmp, MarkerName), []byte("gist-sync\n"), 0o644)
	// Markerless leftover blocked.
	orphanTmp := filepath.Join(fx.root, TmpPrefix+"mystery")
	os.MkdirAll(orphanTmp, 0o755)

	scan := fx.scan(true)
	relink := findAction(scan, "notes")
	restore := findAction(scan, "draft")
	if relink == nil || relink.Kind != ActionRelink {
		t.Fatalf("want relink: %+v", scan.Actions)
	}
	if restore == nil || restore.Kind != ActionRestore {
		t.Fatalf("want restore: %+v", scan.Actions)
	}
	if findBlocked(scan, TmpPrefix+"mystery") == nil {
		t.Fatalf("markerless leftover must be blocked: %+v", scan.Blocked)
	}
	results := fx.svc.ExecutePlan(context.Background(), fx.root,
		[]*Action{relink, restore}, ExecuteOptions{})
	for _, r := range results {
		if r.Status != "ok" {
			t.Fatalf("execute: %+v", results)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "notes-fa.md"))
	if string(data) != "local edit\n" {
		t.Fatalf("relink lost local file: %q", data)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "draft", "draft-fa.md")); err != nil {
		t.Fatal("restore failed", err)
	}
	// After relink, local difference shows as commit-push.
	scan = fx.scan(false)
	if a := findAction(scan, "notes"); a == nil || a.Kind != ActionCommitPush {
		t.Fatalf("after relink want commit-push: %+v", scan.Actions)
	}
}

func TestRecheckSkipToggleAndCancel(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "a")
	os.WriteFile(filepath.Join(folder, "a-fa.md"), []byte("two\n"), 0o644)
	scan := fx.scan(false)
	a := findAction(scan, "a")
	// World changes after approval.
	os.WriteFile(filepath.Join(folder, "a-en.md"), []byte("new\n"), 0o644)
	results := fx.svc.ExecutePlan(context.Background(), fx.root,
		[]*Action{a}, ExecuteOptions{})
	if results[0].Status != "failed" ||
		!strings.Contains(results[0].Message, "changed since you approved") {
		t.Fatalf("recheck: %+v", results)
	}

	// Toggle off -> skipped.
	scan = fx.scan(false)
	a = findAction(scan, "a")
	a.Selected = false
	results = fx.svc.ExecutePlan(context.Background(), fx.root,
		[]*Action{a}, ExecuteOptions{})
	if results[0].Status != "skipped" {
		t.Fatalf("toggle: %+v", results)
	}

	// Cancelled context -> unfinished reported.
	scan = fx.scan(false)
	a = findAction(scan, "a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results = fx.svc.ExecutePlan(ctx, fx.root, []*Action{a}, ExecuteOptions{})
	if results[0].Status != "skipped" ||
		!strings.Contains(results[0].Message, "not started") {
		t.Fatalf("cancel: %+v", results)
	}
}

func TestDeleteProtection(t *testing.T) {
	fx := newFixture(t)
	g := fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "a")
	os.WriteFile(filepath.Join(folder, "a-fa.md"), []byte("dirty\n"), 0o644)

	_, err := fx.svc.DeleteGist(context.Background(), fx.root, g, false)
	if err == nil || len(fx.api.deleted) != 0 {
		t.Fatalf("dirty delete must refuse before API: err=%v deleted=%v", err, fx.api.deleted)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatal("folder must survive refused delete")
	}
	msg, err := fx.svc.DeleteGist(context.Background(), fx.root, g, true)
	if err != nil || len(fx.api.deleted) != 1 {
		t.Fatalf("forced delete: %v %q", err, msg)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatal("folder must be removed after forced delete")
	}
}

func TestLock(t *testing.T) {
	root := t.TempDir()
	release, _, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := AcquireLock(root); err == nil {
		t.Fatal("second lock must fail")
	}
	release()
	// Stale lock from a dead pid is taken over.
	os.WriteFile(filepath.Join(root, LockName), []byte("999999 2020-01-01 00:00\n"), 0o644)
	release, notice, err := AcquireLock(root)
	if err != nil || notice == "" {
		t.Fatalf("stale takeover: err=%v notice=%q", err, notice)
	}
	release()
}

func TestModelAndSafeNames(t *testing.T) {
	if got := BaseNameFromFiles([]string{"useful-links-fa.md", "useful-links-en.md"}); got != "useful-links" {
		t.Fatal(got)
	}
	if got := BaseNameFromFiles([]string{"useful-links-fa.md", "other-en.md"}); got != "" {
		t.Fatal("mixed must be empty", got)
	}
	g := &Gist{ID: idA, Files: []string{"con-fa.md"}}
	// con is a valid base name; folder "con" is Windows-reserved.
	if got := SafeFolderName(g, nil); got != "con-"+idA[:8] {
		t.Fatal("reserved:", got)
	}
	g2 := &Gist{ID: idB, Files: []string{".hidden"}}
	if got := SafeFolderName(g2, nil); !strings.HasSuffix(got, "-"+idB[:8]) {
		t.Fatal("hidden:", got)
	}
	g3 := &Gist{ID: idC, Files: []string{"notes-fa.md"}}
	if got := SafeFolderName(g3, map[string]bool{"notes": true}); got != "notes-"+idC[:8] {
		t.Fatal("taken:", got)
	}
	if got := SafeFolderName(g3, nil); got != "notes" {
		t.Fatal("standard kept:", got)
	}
}

func TestConfigRoundTripAndLegacy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	appdata := filepath.Join(home, "appdata")
	t.Setenv("APPDATA", appdata)
	root := filepath.Join(home, "my-gists")
	if err := SaveRoot(root); err != nil {
		t.Fatal(err)
	}
	if got := SavedRoot(); got != root {
		t.Fatalf("saved root = %q want %q", got, root)
	}
	// Legacy location still read when current is absent.
	os.RemoveAll(appdata)
	legacy := filepath.Join(home, ".config", "gist-sync")
	os.MkdirAll(legacy, 0o755)
	os.WriteFile(filepath.Join(legacy, "config.json"),
		[]byte(`{"root_dir":"`+filepath.ToSlash(root)+`"}`), 0o644)
	if got := SavedRoot(); filepath.Clean(got) != filepath.Clean(root) {
		t.Fatalf("legacy root = %q", got)
	}
}

func TestSyncOneScan(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	fx.addGist(idB, true, map[string]string{"b-fa.md": "one\n"})
	fa := fx.cloneLocal(idA, "a")
	fb := fx.cloneLocal(idB, "b")
	os.WriteFile(filepath.Join(fa, "a-fa.md"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(fb, "b-fa.md"), []byte("two\n"), 0o644)
	scan := fx.svc.Scan(context.Background(), fx.root,
		ScanOptions{IncludeNew: false, OnlyName: "a"})
	if len(scan.Actions) != 1 || scan.Actions[0].Name != "a" {
		t.Fatalf("sync one: %+v", scan.Actions)
	}
}

func TestDetailAndDiff(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"notes-fa.md": "one\ntwo\n"})
	folder := fx.cloneLocal(idA, "notes")
	os.WriteFile(filepath.Join(folder, "notes-fa.md"), []byte("one\nTWO\nthree\n"), 0o644)
	os.WriteFile(filepath.Join(folder, "notes-en.md"), []byte("hello\n"), 0o644)
	scan := fx.scan(true)
	d := fx.svc.Detail(context.Background(), fx.root, "notes", scan)
	if d.Branch != "main" || !d.HasCounts || d.Ahead != 0 || d.Behind != 0 {
		t.Fatalf("detail meta: %+v", d)
	}
	if d.Visibility != "public" || !strings.Contains(d.RemoteURL, "gist.github.com") {
		t.Fatalf("detail remote: %+v", d)
	}
	if len(d.Changes) != 2 {
		t.Fatalf("changes: %+v", d.Changes)
	}
	for _, c := range d.Changes {
		if c.Path == "notes-fa.md" && (c.Added != 2 || c.Deleted != 1) {
			t.Fatalf("fa counts: %+v", c)
		}
		if c.Path == "notes-en.md" && (c.Status != "new" || c.Added != 1) {
			t.Fatalf("en counts: %+v", c)
		}
	}
	if len(d.Commits) != 1 || d.Commits[0].Subject != "seed" {
		t.Fatalf("commits: %+v", d.Commits)
	}
	diff := fx.svc.Diff(context.Background(), folder, "notes-fa.md")
	if !strings.Contains(diff, "+TWO") || !strings.Contains(diff, "-two") {
		t.Fatalf("diff:\n%s", diff)
	}
	diff = fx.svc.Diff(context.Background(), folder, "notes-en.md")
	if !strings.Contains(diff, "+hello") {
		t.Fatalf("new file diff:\n%s", diff)
	}
}

func TestCommitMessageAndFilesSubset(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "a")
	os.WriteFile(filepath.Join(folder, "a-fa.md"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(folder, "a-en.md"), []byte("english\n"), 0o644)
	scan := fx.scan(false)
	a := findAction(scan, "a")
	if a.CommitMessage == "" ||
		!strings.Contains(strings.Join(a.Detail, " "), "commit message:") {
		t.Fatalf("plan must show commit message: %+v", a)
	}
	a.CommitMessage = "my message"
	a.CommitFiles = []string{"a-fa.md"}
	results := fx.svc.ExecutePlan(context.Background(), fx.root,
		[]*Action{a}, ExecuteOptions{})
	if results[0].Status != "ok" {
		t.Fatalf("execute: %+v", results)
	}
	subject := fx.git(folder, "log", "-1", "--format=%s")
	if subject != "my message" {
		t.Fatalf("commit subject = %q", subject)
	}
	// Unticked file stays local, not committed.
	if _, err := os.Stat(filepath.Join(folder, "a-en.md")); err != nil {
		t.Fatal(err)
	}
	out := fx.git(fx.bareDir, "--git-dir="+filepath.Join(fx.bareDir, idA+".git"),
		"ls-tree", "--name-only", "main")
	if strings.Contains(out, "a-en.md") {
		t.Fatal("unticked file was committed")
	}
}

func TestRootLogic(t *testing.T) {
	home := t.TempDir()
	// os.UserHomeDir reads HOME on Unix/macOS but USERPROFILE on
	// Windows; set both so the fake home is the home everywhere.
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// Home itself and system folders are refused with guidance,
	// however the path is spelled.
	for _, spelling := range []string{home, home + string(filepath.Separator)} {
		if err := ValidateRoot(spelling); err == nil ||
			!strings.Contains(err.Error(), "home folder") {
			t.Fatalf("home root %q: %v", spelling, err)
		}
	}
	// A symlink/junction alias of home is still home (macOS
	// /var -> /private/var, Windows junctions).
	alias := filepath.Join(t.TempDir(), "home-alias")
	if err := os.Symlink(home, alias); err == nil {
		if err := ValidateRoot(alias); err == nil ||
			!strings.Contains(err.Error(), "home folder") {
			t.Fatalf("home alias root: %v", err)
		}
		if !samePath(alias, home) || samePath(home, filepath.Join(home, "gists")) {
			t.Fatal("samePath alias/subfolder mismatch")
		}
	}
	if _, err := CheckRoot(filepath.Join(home, "a-file")); err == nil {
		// not existing yet is fine; create file then check
		os.WriteFile(filepath.Join(home, "a-file"), []byte("x"), 0o644)
		if _, err := CheckRoot(filepath.Join(home, "a-file")); err == nil {
			t.Fatal("file root must error")
		}
	}
	// Missing folder preview says it will be created.
	status, err := CheckRoot(filepath.Join(home, "new-gists"))
	if err != nil || !strings.Contains(status, "will create") {
		t.Fatalf("missing root preview: %q %v", status, err)
	}
	// Inside a git repo is refused.
	repo := filepath.Join(home, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.WriteFile(filepath.Join(repo, ".git", "config"), []byte(""), 0o644)
	if err := ValidateRoot(filepath.Join(repo, "gists")); err == nil ||
		!strings.Contains(err.Error(), "inside a git repository") {
		t.Fatalf("inside repo: %v", err)
	}
}

func TestSystemFoldersIgnoredAndSymlinkBlocked(t *testing.T) {
	fx := newFixture(t)
	for _, name := range []string{"$RECYCLE.BIN", "System Volume Information", ".obsidian"} {
		os.MkdirAll(filepath.Join(fx.root, name), 0o755)
	}
	os.WriteFile(filepath.Join(fx.root, "desktop.ini"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(fx.root, "loose.md"), []byte("x"), 0o644)
	target := filepath.Join(fx.t.TempDir(), "elsewhere")
	os.MkdirAll(target, 0o755)
	if err := os.Symlink(target, filepath.Join(fx.root, "linked")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	scan := fx.scan(true)
	for _, b := range scan.Blocked {
		if b.Name == "$RECYCLE.BIN" || b.Name == "System Volume Information" ||
			b.Name == ".obsidian" || b.Name == "desktop.ini" {
			t.Fatalf("system/editor noise must be ignored: %+v", scan.Blocked)
		}
	}
	if findBlocked(scan, "loose.md") == nil {
		t.Fatal("loose file must be reported")
	}
	if b := findBlocked(scan, "linked"); b == nil ||
		!strings.Contains(strings.Join(b.Reasons, " "), "symlink") {
		t.Fatalf("symlink folder must be blocked: %+v", scan.Blocked)
	}
}

func TestMoveLinkedFoldersSafety(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	fx.cloneLocal(idA, "a")
	// Unlinked folder stays.
	os.MkdirAll(filepath.Join(fx.root, "draft"), 0o755)
	newRoot := filepath.Join(fx.t.TempDir(), "new-root")
	os.MkdirAll(newRoot, 0o755)

	// Nothing moves without the explicit call.
	if _, err := os.Stat(filepath.Join(newRoot, "a")); !os.IsNotExist(err) {
		t.Fatal("nothing may move before confirmation")
	}
	moved, skipped, err := MoveLinkedFolders(context.Background(), fx.svc, fx.root, newRoot)
	if err != nil || len(moved) != 1 || len(skipped) != 0 {
		t.Fatalf("move: moved=%v skipped=%v err=%v", moved, skipped, err)
	}
	if _, err := os.Stat(filepath.Join(newRoot, "a", "a-fa.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, "draft")); err != nil {
		t.Fatal("unlinked folder must stay")
	}
	// Existing target is skipped, never overwritten.
	fx.cloneLocal(idA, "a")
	moved, skipped, err = MoveLinkedFolders(context.Background(), fx.svc, fx.root, newRoot)
	if err != nil || len(moved) != 0 || len(skipped) != 1 {
		t.Fatalf("collision move: moved=%v skipped=%v err=%v", moved, skipped, err)
	}
}

func TestDetectRootCandidate(t *testing.T) {
	fx := newFixture(t)
	fx.addGist(idA, true, map[string]string{"a-fa.md": "one\n"})
	folder := fx.cloneLocal(idA, "a")
	if got := DetectRootCandidate(fx.root); got != fx.root {
		t.Fatalf("root detect = %q", got)
	}
	if got := DetectRootCandidate(folder); got != fx.root {
		t.Fatalf("inside gist detect = %q", got)
	}
	if got := DetectRootCandidate(fx.t.TempDir()); got != "" {
		t.Fatalf("empty detect = %q", got)
	}
}
