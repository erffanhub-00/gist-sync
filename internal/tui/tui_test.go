package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/gist-sync/internal/core"
)

func fakeModel(w, h int) Model {
	scan := &core.Scan{
		Root: "/tmp/gists", Account: "tester", GitHubOK: true,
		Gists: []*core.Gist{
			{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Public: true, Files: []string{"notes-fa.md"}},
			{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Public: false, Files: []string{"secret-fa.md"}},
		},
		Actions: []*core.Action{
			{Kind: core.ActionCommitPush, Name: "notes", Selected: true,
				CommitMessage: "auto update: 2026-12-29 21:00",
				Detail:        []string{"changed: notes-fa.md", "commit message: auto update: 2026-12-29 21:00"}},
			{Kind: core.ActionClone, Name: "secret", Selected: true,
				Detail: []string{"missing locally (secret gist)"}},
		},
		Blocked:  []core.Blocked{{Name: "broken", Reasons: []string{"changed both here and on GitHub; resolve it first"}}},
		UpToDate: []string{"done-one", "done-two"},
	}
	m := New(&core.Service{}, "/tmp/gists", false, "3.0.0", nil)
	m.scan = scan
	m.state = stMenu
	m.width, m.height = w, h
	return m
}

func checkFits(t *testing.T, m Model, label string) {
	t.Helper()
	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) > m.height {
		t.Errorf("%s: %d lines > height %d", label, len(lines), m.height)
	}
	for i, line := range lines {
		if lipgloss.Width(line) > m.width {
			t.Errorf("%s line %d width %d > %d: %q", label, i, lipgloss.Width(line), m.width, line)
		}
	}
}

func TestViewsFit(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {50, 15}, {200, 50}, {60, 20}} {
		m := fakeModel(size[0], size[1])
		checkFits(t, m, "menu")
		m.state = stScanning
		checkFits(t, m, "scanning")
		m.state = stMenu
		m.chooseMenu(0)
		checkFits(t, m, "plan")
		m.state = stAbout
		checkFits(t, m, "about")
		m.state = stChangeRoot
		m.input = "/tmp/gists"
		checkFits(t, m, "root")
		m.detail = &core.GistDetail{
			Name: "notes", Path: "/tmp/gists/notes", Branch: "main",
			HeadSHA: "abc1234", Ahead: 1, Behind: 0, HasCounts: true,
			Visibility: "public", State: "notes: commit local changes and push",
			RemoteURL: "https://gist.github.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.git",
			Changes: []core.FileChange{
				{Path: "notes-fa.md", Status: "changed", Added: 3, Deleted: 1},
				{Path: "notes-en.md", Status: "new", Added: 10},
			},
			Commits: []core.CommitInfo{{SHA: "abc1234", When: "2026-12-29", Subject: "seed"}},
		}
		m.detailTicked = map[string]bool{"notes-fa.md": true, "notes-en.md": true}
		m.diffLines = []string{"@@ -1 +1 @@", "-old", "+new"}
		m.diffFile = "notes-fa.md"
		m.state = stDetail
		checkFits(t, m, "detail")
		m.state = stEditMessage
		m.input = "my message"
		checkFits(t, m, "edit")
		m.results = []core.Result{{Name: "notes", Status: "ok", Message: "pushed and verified"}}
		m.state = stResults
		checkFits(t, m, "results")
	}
}

func TestMenuNumberKeyAndPlanToggle(t *testing.T) {
	m := fakeModel(100, 40)
	updated, _ := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	m = updated.(Model)
	if m.state != stPlan {
		t.Fatalf("state = %v want plan", m.state)
	}
	if len(m.plan) != 3 { // 2 actions + 1 locked blocked row
		t.Fatalf("plan rows = %d", len(m.plan))
	}
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	if m.plan[0].action.Selected {
		t.Fatal("space must untick")
	}
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = updated.(Model)
	if !m.plan[0].action.Selected || !m.plan[1].action.Selected {
		t.Fatal("a must tick all selectable")
	}
	// Esc cancels back to menu, nothing executed.
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.state != stMenu {
		t.Fatalf("esc state = %v", m.state)
	}
}

func TestPlanEditMessage(t *testing.T) {
	m := fakeModel(100, 40)
	m.chooseMenu(0)
	updated, _ := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m = updated.(Model)
	if m.state != stEditMessage {
		t.Fatalf("state = %v want edit", m.state)
	}
	m.input = "my own message"
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.state != stPlan || m.plan[0].action.CommitMessage != "my own message" {
		t.Fatalf("message not applied: %q state %v", m.plan[0].action.CommitMessage, m.state)
	}
	if !strings.Contains(strings.Join(m.plan[0].action.Detail, " "), "my own message") {
		t.Fatal("plan detail must show edited message")
	}
}

func TestMouseMenuAndPlanClick(t *testing.T) {
	m := fakeModel(100, 40)
	_, _, menuTop := m.menuLayout()
	click := tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress,
		X: 5, Y: menuTop + 2 + 1} // second menu row
	updated, _ := m.mouse(click)
	m = updated.(Model)
	if m.menuIdx != 1 || m.state != stMenu {
		t.Fatalf("first click selects: idx=%d state=%v", m.menuIdx, m.state)
	}
	// Plan row click toggles when already selected.
	m2 := fakeModel(100, 40)
	m2.chooseMenu(0)
	tops := m2.planRowTops()
	if tops[0] < 0 {
		t.Fatal("plan row tops not computed")
	}
	updated, _ = m2.mouse(tea.MouseMsg{Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress, X: 5, Y: tops[0]})
	m2 = updated.(Model)
	if m2.plan[0].action.Selected {
		t.Fatal("click on selected plan row must untick")
	}
	// Wheel scrolls menu report.
	updated, _ = m.mouse(tea.MouseMsg{Button: tea.MouseButtonWheelDown, X: 5, Y: 5})
	m = updated.(Model)
	if m.scroll != 3 {
		t.Fatalf("wheel scroll = %d", m.scroll)
	}
}

func TestDetailKeys(t *testing.T) {
	m := fakeModel(100, 40)
	m.detail = &core.GistDetail{
		Name: "notes", Path: "/tmp/gists/notes", Branch: "main",
		Visibility: "public", State: "notes: commit local changes and push",
		Changes: []core.FileChange{
			{Path: "notes-fa.md", Status: "changed", Added: 1},
			{Path: "notes-en.md", Status: "new", Added: 5},
		},
	}
	m.detailTicked = map[string]bool{"notes-fa.md": true, "notes-en.md": true}
	m.state = stDetail
	// Untick second file, then push -> plan with CommitFiles subset.
	updated, _ := m.key(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	updated, _ = m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	m = updated.(Model)
	if m.state != stPlan {
		t.Fatalf("push state = %v msg=%q", m.state, m.msg)
	}
	a := m.plan[0].action
	if len(a.CommitFiles) != 1 || a.CommitFiles[0] != "notes-fa.md" {
		t.Fatalf("commit files = %v", a.CommitFiles)
	}
}

func TestMenuReasonsAndSelection(t *testing.T) {
	m := fakeModel(120, 40)
	m.scan.Actions = nil
	m.scan.Blocked = nil
	items := m.menu()
	if items[0].enabled || !strings.Contains(items[0].desc, "already up to date") {
		t.Errorf("sync all should explain itself: %+v", items[0])
	}
	if !items[3].enabled {
		t.Error("create must always be enabled (guided flow)")
	}
	if got := m.firstUsableMenu(); got != 1 {
		t.Errorf("selection should start on first usable item, got %d", got)
	}
	view := stripANSI(m.View())
	if strings.Contains(view, "(unavailable)") {
		t.Error("bare (unavailable) must not appear")
	}
}

func TestAboutFooterNoDuplicates(t *testing.T) {
	m := fakeModel(120, 40)
	m.state = stAbout
	view := stripANSI(m.View())
	lines := strings.Split(view, "\n")
	if strings.Count(lines[len(lines)-1], "back") != 1 {
		t.Errorf("about footer should say back once:\n%s", view)
	}
	if len(lines) > 34 {
		t.Errorf("about panel should size to content, got %d lines", len(lines))
	}
}

// sameSuggestedPath compares two suggested paths canonically:
// separator and case differences (Windows) and aliases of the
// parent folder (8.3 short names, symlinks) do not count, but a
// different final folder — e.g. a nested gists\gists — does.
func sameSuggestedPath(got, want string) bool {
	got, want = filepath.Clean(got), filepath.Clean(want)
	if strings.EqualFold(got, want) {
		return true
	}
	if !strings.EqualFold(filepath.Base(got), filepath.Base(want)) {
		return false
	}
	gotInfo, gotErr := os.Stat(filepath.Dir(got))
	wantInfo, wantErr := os.Stat(filepath.Dir(want))
	return gotErr == nil && wantErr == nil && os.SameFile(gotInfo, wantInfo)
}

func TestRootSuggestionNeverNests(t *testing.T) {
	base := t.TempDir()
	gists := filepath.Join(base, "gists")
	if path, _ := rootBeside(gists, "x"); !sameSuggestedPath(path, gists) {
		t.Errorf("folder named gists must suggest itself, got %s", path)
	}
	linked := filepath.Join(base, "work")
	if err := mkdirAll(filepath.Join(linked, "notes", ".git")); err != nil {
		t.Fatal(err)
	}
	if path, _ := rootBeside(linked, "x"); !sameSuggestedPath(path, linked) {
		t.Errorf("folder holding linked gists must suggest itself, got %s", path)
	}
	plain := filepath.Join(base, "plain")
	if err := mkdirAll(plain); err != nil {
		t.Fatal(err)
	}
	if path, _ := rootBeside(plain, "x"); !sameSuggestedPath(path, filepath.Join(plain, "gists")) {
		t.Errorf("plain folder suggests gists inside, got %s", path)
	}
}

func TestGuidedCreateFlow(t *testing.T) {
	root := t.TempDir()
	m := fakeModel(100, 35)
	m.root = root
	m.openNewGist()
	// Invalid name is explained and Enter does not create.
	m.newName = "Bad Name"
	if m.newGistProblem() == "" {
		t.Fatal("invalid name must have a problem")
	}
	// Valid name, fa only.
	m.newName = "useful-links"
	m.newEN = false
	m.newFocus = 3
	m.setInput("", false)
	updated, _ := m.newGistKey("enter", tea.KeyMsg{Type: tea.KeyEnter})
	m = *updated.(*Model)
	if m.state != stNewGistDone {
		t.Fatalf("expected done screen, state=%v msg=%q", m.state, m.msg)
	}
	if _, err := statFile(root + "/useful-links/useful-links-fa.md"); err != nil {
		t.Errorf("starter file missing: %v", err)
	}
	if _, err := statFile(root + "/useful-links/useful-links-en.md"); err == nil {
		t.Error("en file should not exist when unticked")
	}
	// Existing folder is refused with a reason.
	m.openNewGist()
	m.newName = "useful-links"
	if !strings.Contains(m.newGistProblem(), "already exists") {
		t.Errorf("existing folder problem = %q", m.newGistProblem())
	}
	// Cancel creates nothing.
	m.newName = "another-one"
	updated, _ = m.newGistKey("esc", tea.KeyMsg{Type: tea.KeyEsc})
	m = *updated.(*Model)
	if _, err := statFile(root + "/another-one"); err == nil {
		t.Error("cancel must not create the folder")
	}
}

func mkdirAll(path string) error                { return os.MkdirAll(path, 0o755) }
func statFile(path string) (os.FileInfo, error) { return os.Stat(path) }
