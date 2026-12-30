// Package tui is gist-sync's Bubbletea interface, in sync-all's
// design language: startup scan report first, button menu below,
// plan + confirmation before any change, mouse and number keys.
package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erffanhub-00/gist-sync/internal/core"
)

type state int

const (
	stScanning state = iota
	stMenu
	stPlan
	stPick
	stCreateForm
	stDeleteConfirm
	stChangeRoot
	stAbout
	stExecuting
	stResults
	stDetail
	stEditMessage
	stMoveRoot
	stLoading
	stNewGist
	stNewGistDone
)

type pickPurpose int

const (
	pickSyncOne pickPurpose = iota
	pickDetail
	pickCreate
	pickDelete
)

// LockHolder carries the per-root lock release across root changes.
type LockHolder struct {
	Release func()
}

type scanProgress struct {
	mu   sync.Mutex
	step string
}

func (p *scanProgress) set(step string) {
	p.mu.Lock()
	p.step = step
	p.mu.Unlock()
}
func (p *scanProgress) get() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.step
}

type scanDoneMsg struct{ scan *core.Scan }
type resultMsg struct{ r core.Result }
type execDoneMsg struct{ results []core.Result }
type deleteStateMsg struct {
	folder string
	dirty  int
	ahead  int
	exists bool
}
type deleteDoneMsg struct {
	message string
	err     error
}
type tickMsg struct{}
type detailMsg struct{ d *core.GistDetail }
type diffMsg struct {
	file string
	text string
}

type planRow struct {
	action     *core.Action // nil for locked rows
	blocked    *core.Blocked
	selectable bool
	note       string
}

type pickRow struct {
	title string
	desc  string
	name  string // folder/gist name key
	gist  *core.Gist
}

type Model struct {
	svc       *core.Service
	root      string
	version   string
	lock      *LockHolder
	ctx       context.Context
	cancel    context.CancelFunc
	state     state
	scan      *core.Scan
	progress  *scanProgress
	menuIdx   int
	scroll    int
	msg       string
	frame     int
	width     int
	height    int
	needSetup bool

	planTitle string
	plan      []planRow
	planIdx   int

	pickTitle   string
	pickPurpose pickPurpose
	pick        []pickRow
	pickIdx     int

	// create form
	createAction  *core.Action
	createQueue   []*core.Action
	pendingPlan   []*core.Action
	formSecret    bool
	formDesc      string
	formFocusDesc bool

	// delete
	deleteGist   *core.Gist
	deleteFolder string
	deleteDirty  int
	deleteAhead  int
	deleteExists bool
	deleteLoaded bool
	deleteArmed  bool

	input         string // shared text field (root / commit message)
	cursor        int    // cursor position in input, in runes
	inputSelected bool   // whole input highlighted; typing replaces it
	suggestions   []rootSuggestion
	suggestIdx    int

	// detail page
	detail          *core.GistDetail
	detailIdx       int
	detailTicked    map[string]bool
	diffLines       []string
	diffFile        string
	diffScroll      int
	detailFocusDiff bool
	commitMsg       string
	detailReturn    state

	// root-change move offer
	pendingOldRoot string
	pendingMove    []string
	oldLockRelease func()

	// guided new-gist form
	newName    string
	newFA      bool
	newEN      bool
	newSecret  bool
	newDesc    string
	newFocus   int // 0 name, 1 languages, 2 visibility, 3 description
	newFolder  string
	pendingNew string // create this folder's gist after the rescan

	// edit-message screen
	editReturn state
	editAction *core.Action

	results   []core.Result
	remaining int
	resCh     chan core.Result
	execDone  chan []core.Result
	execStop  context.CancelFunc
	stopping  bool
}

// New builds the TUI model. lock may be nil (tests).
func New(svc *core.Service, root string, needSetup bool, version string, lock *LockHolder, setupMsg ...string) Model {
	ctx, cancel := context.WithCancel(context.Background())
	m := Model{
		svc: svc, root: root, version: version, needSetup: needSetup,
		ctx: ctx, cancel: cancel, state: stScanning,
		progress: &scanProgress{}, width: 100, height: 40,
	}
	m.lock = lock
	if len(setupMsg) > 0 {
		m.msg = setupMsg[0]
	}
	if needSetup {
		if root == "" {
			root = core.DefaultRoot()
		}
		m.root = root
		m.state = stChangeRoot
		m.openRootPicker(root)
	}
	return m
}

type rootSuggestion struct {
	path  string
	label string
}

// rootSuggestions builds the Tab-cycle list for the root picker:
// the proposed/current root first (prefilled, Enter accepts it),
// then ~/gists, a gists folder next to the executable, and the
// current folder. Duplicates are removed.
func rootSuggestions(proposed string) []rootSuggestion {
	var out []rootSuggestion
	seen := map[string]bool{}
	add := func(path, label string) {
		if path == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(path))
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, rootSuggestion{path, label})
	}
	add(proposed, "suggested")
	add(core.DefaultRoot(), "in your home folder")
	if exe, err := os.Executable(); err == nil {
		path, label := rootBeside(filepath.Dir(exe), "next to gist-sync itself")
		add(path, label)
	}
	if cwd, err := os.Getwd(); err == nil {
		path, label := rootBeside(cwd, "the folder you started gist-sync from")
		add(path, label)
	}
	return out
}

// openRootPicker prefills the proposed root, selected, so Enter
// alone accepts it and typing/pasting replaces it.
// rootBeside suggests base itself when it already is the gists
// root (named "gists" or holding linked gist folders), never a
// nested base/gists. Otherwise it suggests base/gists.
func rootBeside(base, label string) (string, string) {
	if strings.EqualFold(filepath.Base(base), "gists") || holdsLinkedGists(base) {
		return base, label + " (already your gists root)"
	}
	return filepath.Join(base, "gists"), label
}

func holdsLinkedGists(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, e.Name(), ".git")); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (m *Model) openRootPicker(proposed string) {
	m.suggestions = rootSuggestions(proposed)
	m.suggestIdx = 0
	m.setInput(proposed, true)
}

func (m *Model) cycleSuggestion(dir int) {
	if len(m.suggestions) == 0 {
		return
	}
	m.suggestIdx = (m.suggestIdx + dir + len(m.suggestions)) % len(m.suggestions)
	m.setInput(m.suggestions[m.suggestIdx].path, true)
	m.msg = ""
}

func (m Model) Init() tea.Cmd {
	if m.needSetup {
		return tickCmd()
	}
	return tea.Batch(m.scanCmd(), tickCmd())
}

func tickCmd() tea.Cmd {
	return tea.Tick(140*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m Model) spinner() string { return spinnerFrames[m.frame%len(spinnerFrames)] }

func (m Model) scanCmd() tea.Cmd {
	root, progress, svc, ctx := m.root, m.progress, m.svc, m.ctx
	return func() tea.Msg {
		scan := svc.Scan(ctx, root, core.ScanOptions{
			IncludeNew: true,
			OnStep:     progress.set,
		})
		return scanDoneMsg{scan}
	}
}

func (m *Model) startScan() tea.Cmd {
	m.state = stScanning
	m.msg = ""
	m.scroll = 0
	m.progress.set("")
	return tea.Batch(m.scanCmd(), tickCmd())
}

type menuItem struct {
	title   string
	desc    string
	enabled bool
	note    string
}

func (m Model) menu() []menuItem {
	var ready, clones, creates int
	if m.scan != nil {
		for _, a := range m.scan.Actions {
			ready++
			if a.Kind == core.ActionClone {
				clones++
			}
			if a.Kind == core.ActionCreate {
				creates++
			}
		}
	}
	blocked := 0
	if m.scan != nil {
		blocked = len(m.scan.Blocked)
	}
	ghOK := m.scan != nil && m.scan.GitHubOK
	gists := 0
	if m.scan != nil {
		gists = len(m.scan.Gists)
	}
	syncDesc := "everything is already up to date"
	if ready > 0 {
		syncDesc = fmt.Sprintf("run the plan for %d ready item(s), after your confirmation", ready)
	}
	folders := ready + blocked
	if m.scan != nil {
		folders += len(m.scan.UpToDate)
	}
	folderDesc := "pick one folder, sync only that"
	detailDesc := "branch, changes, diff, commits, actions"
	if folders == 0 {
		folderDesc = "no gist folders here yet — create one below"
		detailDesc = "no gist folders here yet — create one below"
	}
	createDesc := "name it here; folder and starter file are made for you"
	if creates > 0 {
		createDesc = fmt.Sprintf("publish %d ready new folder(s), or start a new one", creates)
	}
	deleteDesc := "delete on GitHub; local folder protected"
	if !ghOK {
		deleteDesc = "needs GitHub — fix the report problem, then rescan (r)"
	} else if gists == 0 {
		deleteDesc = "you have no gists on GitHub yet"
	}
	items := []menuItem{
		{"Sync all", syncDesc, ready > 0, "Everything is already up to date, so there is nothing to sync. Nothing was changed."},
		{"Sync one gist", folderDesc, folders > 0, "No gist folders here yet. Choose Create new gist to make the first one."},
		{"Gist details", detailDesc, folders > 0, "No gist folders here yet. Choose Create new gist to make the first one."},
		{"Create new gist", createDesc, true, ""},
		{"Delete a gist", deleteDesc, ghOK && gists > 0, deleteDesc},
		{"Open root folder", "show the gists root in your file manager", true, ""},
		{"Change root", "choose a different gists root folder", true, ""},
		{"About", "version, shortcuts and links", true, ""},
		{"Exit", "close gist-sync", true, ""},
	}
	return items
}

// firstUsableMenu is where selection starts after a scan: the
// first item that actually does something, never an unavailable one.
func (m Model) firstUsableMenu() int {
	for i, item := range m.menu() {
		if item.enabled {
			return i
		}
	}
	return 0
}

func (m *Model) chooseMenu(i int) tea.Cmd {
	items := m.menu()
	if i < 0 || i >= len(items) {
		return nil
	}
	item := items[i]
	if !item.enabled {
		m.msg = item.note
		return nil
	}
	m.msg = ""
	switch i {
	case 0: // Sync all
		m.openPlan("Sync all — confirm the plan", m.scan.Actions, m.scan.Blocked)
	case 1: // Sync one
		names := map[string]bool{}
		for _, a := range m.scan.Actions {
			names[a.Name] = true
		}
		for _, b := range m.scan.Blocked {
			names[b.Name] = true
		}
		for _, n := range m.scan.UpToDate {
			names[n] = true
		}
		var rows []pickRow
		for name := range names {
			rows = append(rows, pickRow{title: name, name: name, desc: m.nameState(name)})
		}
		sort.Slice(rows, func(a, b int) bool {
			return strings.ToLower(rows[a].name) < strings.ToLower(rows[b].name)
		})
		m.openPick(pickSyncOne, "Sync one gist", rows)
	case 2: // Details
		names := map[string]bool{}
		for _, a := range m.scan.Actions {
			names[a.Name] = true
		}
		for _, b := range m.scan.Blocked {
			names[b.Name] = true
		}
		for _, n := range m.scan.UpToDate {
			names[n] = true
		}
		var rows []pickRow
		for name := range names {
			rows = append(rows, pickRow{title: name, name: name, desc: m.nameState(name)})
		}
		sort.Slice(rows, func(a, b int) bool {
			return strings.ToLower(rows[a].name) < strings.ToLower(rows[b].name)
		})
		m.openPick(pickDetail, "Gist details — pick a gist", rows)
	case 3: // Create — always works, guided if no folder is ready
		rows := []pickRow{{title: "Start a new gist…", name: "\x00new",
			desc: "name it here; the folder and starter file are made for you"}}
		_ = rows
		for _, a := range m.scan.Actions {
			if a.Kind == core.ActionCreate {
				rows = append(rows, pickRow{
					title: a.Name, name: a.Name,
					desc: strings.Join(a.Detail, " · "),
				})
			}
		}
		for _, b := range m.scan.Blocked {
			rows = append(rows, pickRow{
				title: b.Name, name: b.Name,
				desc: "not ready: " + strings.Join(b.Reasons, " "),
			})
		}
		m.openPick(pickCreate, "Create a new gist", rows)
	case 4: // Delete
		var rows []pickRow
		for _, g := range m.scan.Gists {
			rows = append(rows, pickRow{
				title: core.FolderNameForGist(g), name: core.FolderNameForGist(g),
				desc: fmt.Sprintf("%s · %s", g.Visibility(), strings.Join(g.Files, ", ")),
				gist: g,
			})
		}
		sort.Slice(rows, func(a, b int) bool {
			return strings.ToLower(rows[a].name) < strings.ToLower(rows[b].name)
		})
		m.openPick(pickDelete, "Delete a gist (fresh list from GitHub)", rows)
	case 5: // Open root folder
		if err := platformOpen(m.root); err != nil {
			m.msg = "Could not open " + m.root + " in your file manager: " + err.Error()
		} else {
			m.msg = "Opened " + m.root + " in your file manager."
		}
	case 6:
		m.openRootPicker(m.root)
		m.state = stChangeRoot
	case 7:
		m.state = stAbout
		m.scroll = 0
	case 8:
		m.cancel()
		return tea.Quit
	}
	return nil
}

func (m Model) nameState(name string) string {
	for _, a := range m.scan.Actions {
		if a.Name == name {
			return a.Label()[len(name)+2:]
		}
	}
	for _, b := range m.scan.Blocked {
		if b.Name == name {
			return "blocked — see the report"
		}
	}
	return "up to date"
}

func (m *Model) openPick(purpose pickPurpose, title string, rows []pickRow) {
	for i := range rows {
		rows[i].title = core.SanitizeText(rows[i].title)
		rows[i].desc = core.SanitizeText(rows[i].desc)
	}
	m.pickPurpose = purpose
	m.pickTitle = title
	m.pick = rows
	m.pickIdx = 0
	m.scroll = 0
	m.state = stPick
}

func (m *Model) openPlan(title string, actions []*core.Action, blocked []core.Blocked) {
	m.planTitle = title
	m.plan = nil
	for _, a := range actions {
		row := planRow{action: a, selectable: true}
		if a.Kind == core.ActionCreate && (m.scan == nil || !m.scan.GitHubOK) {
			row.selectable = false
			a.Selected = false
			row.note = "GitHub could not be checked, so creating is unavailable"
		}
		m.plan = append(m.plan, row)
	}
	for i := range blocked {
		b := blocked[i]
		m.plan = append(m.plan, planRow{blocked: &b, selectable: false,
			note: strings.Join(b.Reasons, " ")})
	}
	m.planIdx = 0
	m.scroll = 0
	m.state = stPlan
}

func (m *Model) choosePick() tea.Cmd {
	if len(m.pick) == 0 {
		return nil
	}
	row := m.pick[m.pickIdx]
	switch m.pickPurpose {
	case pickDetail:
		return m.openDetail(row.name)
	case pickSyncOne:
		var actions []*core.Action
		var blocked []core.Blocked
		for _, a := range m.scan.Actions {
			if a.Name == row.name {
				actions = append(actions, a)
			}
		}
		for _, b := range m.scan.Blocked {
			if b.Name == row.name {
				blocked = append(blocked, b)
			}
		}
		if len(actions) == 0 && len(blocked) == 0 {
			m.msg = row.name + " is already up to date. Nothing was changed."
			m.state = stMenu
			return nil
		}
		m.openPlan("Sync one gist — "+row.name, actions, blocked)
	case pickCreate:
		if row.name == "\x00new" {
			m.openNewGist()
			return nil
		}
		for _, b := range m.scan.Blocked {
			if b.Name == row.name {
				m.msg = row.name + " is not ready: " + strings.Join(b.Reasons, " ") +
					" Fix that, then press r in the menu to rescan. A valid folder looks like useful-links/ containing useful-links-fa.md and/or useful-links-en.md."
				m.state = stMenu
				return nil
			}
		}
		for _, a := range m.scan.Actions {
			if a.Kind == core.ActionCreate && a.Name == row.name {
				m.pendingPlan = []*core.Action{a}
				m.createQueue = []*core.Action{a}
				m.nextCreateForm()
				return nil
			}
		}
	case pickDelete:
		m.deleteGist = row.gist
		m.deleteLoaded = false
		m.deleteArmed = false
		m.state = stDeleteConfirm
		svc, root, gist, ctx := m.svc, m.root, row.gist, m.ctx
		return func() tea.Msg {
			folder, dirty, ahead, exists := svc.LocalDeleteState(ctx, root, gist)
			return deleteStateMsg{folder, dirty, ahead, exists}
		}
	}
	return nil
}

// nextCreateForm shows the public/secret + description form for the
// next queued create, or starts execution when the queue is empty.
func (m *Model) nextCreateForm() tea.Cmd {
	if len(m.createQueue) == 0 {
		return m.startExecute(m.pendingPlan)
	}
	m.createAction = m.createQueue[0]
	m.createQueue = m.createQueue[1:]
	m.formSecret = true
	m.formDesc = ""
	m.formFocusDesc = false
	m.state = stCreateForm
	return nil
}

func (m *Model) confirmPlan() tea.Cmd {
	var selected []*core.Action
	for _, row := range m.plan {
		if row.selectable && row.action != nil && row.action.Selected {
			selected = append(selected, row.action)
		}
	}
	if len(selected) == 0 {
		m.msg = "Nothing is ticked, so nothing will run. Tick at least one item with Space, or press Esc to go back."
		return nil
	}
	m.msg = ""
	m.pendingPlan = selected
	m.createQueue = nil
	for _, a := range selected {
		if a.Kind == core.ActionCreate && !a.CreateAsked {
			m.createQueue = append(m.createQueue, a)
		}
	}
	return m.nextCreateForm()
}

func (m *Model) startExecute(actions []*core.Action) tea.Cmd {
	m.state = stExecuting
	m.results = nil
	m.remaining = len(actions)
	m.stopping = false
	m.resCh = make(chan core.Result, len(actions)+1)
	m.execDone = make(chan []core.Result, 1)
	ctx, stop := context.WithCancel(m.ctx)
	m.execStop = stop
	svc, root, resCh, doneCh := m.svc, m.root, m.resCh, m.execDone
	go func() {
		results := svc.ExecutePlan(ctx, root, actions, core.ExecuteOptions{
			OnResult: func(r core.Result) { resCh <- r },
		})
		doneCh <- results
	}()
	return tea.Batch(m.waitResult(), tickCmd())
}

func (m Model) waitResult() tea.Cmd {
	resCh := m.resCh
	return func() tea.Msg { return resultMsg{<-resCh} }
}

func (m Model) waitDone() tea.Cmd {
	doneCh := m.execDone
	return func() tea.Msg { return execDoneMsg{<-doneCh} }
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.frame++
		if m.state == stScanning || m.state == stExecuting {
			return m, tickCmd()
		}
		return m, nil
	case scanDoneMsg:
		m.scan = msg.scan
		m.state = stMenu
		m.scroll = 0
		m.menuIdx = m.firstUsableMenu()
		if m.pendingNew != "" {
			name := m.pendingNew
			m.pendingNew = ""
			for _, a := range m.scan.Actions {
				if a.Kind == core.ActionCreate && a.Name == name {
					a.CreateSecret = m.newSecret
					a.CreateDesc = m.newDesc
					a.CreateAsked = true
					m.pendingPlan = []*core.Action{a}
					return m, m.startExecute(m.pendingPlan)
				}
			}
			m.msg = name + "/ is ready in the root. Choose Create new gist when you want to publish it."
		}
		return m, nil
	case resultMsg:
		m.results = append(m.results, msg.r)
		m.remaining--
		if m.remaining > 0 {
			return m, m.waitResult()
		}
		return m, m.waitDone()
	case execDoneMsg:
		m.results = msg.results
		m.state = stResults
		m.scroll = 0
		return m, nil
	case deleteStateMsg:
		m.deleteFolder, m.deleteDirty, m.deleteAhead, m.deleteExists =
			msg.folder, msg.dirty, msg.ahead, msg.exists
		m.deleteLoaded = true
		return m, nil
	case detailMsg:
		if m.state != stLoading {
			return m, nil // user already went back
		}
		m.detail = msg.d
		m.detailIdx = 0
		m.diffScroll = 0
		m.detailFocusDiff = false
		m.detailTicked = map[string]bool{}
		for _, c := range msg.d.Changes {
			m.detailTicked[c.Path] = true
		}
		m.commitMsg = ""
		for _, a := range m.scan.Actions {
			if a.Name == msg.d.Name && a.Kind == core.ActionCommitPush {
				m.commitMsg = a.CommitMessage
			}
		}
		m.state = stDetail
		return m, m.diffCmd()
	case diffMsg:
		if m.detail != nil && len(m.detail.Changes) > 0 &&
			m.detail.Changes[m.detailIdx].Path == msg.file {
			m.diffFile = msg.file
			m.diffLines = strings.Split(strings.TrimRight(msg.text, "\n"), "\n")
			m.diffScroll = 0
		}
		return m, nil
	case deleteDoneMsg:
		if msg.err != nil {
			m.results = []core.Result{{Name: core.FolderNameForGist(m.deleteGist),
				Status: "failed", Message: msg.err.Error()}}
		} else {
			m.results = []core.Result{{Name: core.FolderNameForGist(m.deleteGist),
				Status: "ok", Message: msg.message}}
		}
		m.state = stResults
		return m, nil
	case tea.MouseMsg:
		return m.mouse(msg)
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m Model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if m.state == stExecuting {
			m.stopExecute()
			return m, nil
		}
		m.cancel()
		return m, tea.Quit
	}
	switch m.state {
	case stLoading:
		if key == "esc" || key == "q" {
			m.state = stMenu
		}
		return m, nil
	case stMoveRoot:
		updated, cmd := m.moveRootKey(key)
		return *updated.(*Model), cmd
	case stNewGist:
		updated, cmd := m.newGistKey(key, msg)
		return *updated.(*Model), cmd
	case stNewGistDone:
		updated, cmd := m.newGistDoneKey(key)
		return *updated.(*Model), cmd
	case stDetail:
		updated, cmd := m.detailKey(key, msg)
		return *updated.(*Model), cmd
	case stEditMessage:
		updated, cmd := m.editMessageKey(key, msg)
		return *updated.(*Model), cmd
	case stScanning:
		if key == "q" || key == "esc" {
			m.cancel()
			return m, tea.Quit
		}
	case stMenu:
		items := m.menu()
		switch key {
		case "up", "k":
			if m.menuIdx > 0 {
				m.menuIdx--
			}
		case "down", "j":
			if m.menuIdx < len(items)-1 {
				m.menuIdx++
			}
		case "pgup":
			m.scroll = max(0, m.scroll-10)
		case "pgdown":
			m.scroll += 10
		case "r":
			return m, m.startScan()
		case "enter":
			return m, m.chooseMenu(m.menuIdx)
		case "q", "esc":
			m.cancel()
			return m, tea.Quit
		default:
			if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
				idx := int(key[0] - '1')
				if idx < len(items) {
					m.menuIdx = idx
					return m, m.chooseMenu(idx)
				}
			}
			if key == "0" {
				m.cancel()
				return m, tea.Quit
			}
		}
	case stPlan:
		switch key {
		case "up", "k":
			if m.planIdx > 0 {
				m.planIdx--
			}
		case "down", "j":
			if m.planIdx < len(m.plan)-1 {
				m.planIdx++
			}
		case "pgup":
			m.planIdx = max(0, m.planIdx-10)
		case "pgdown":
			m.planIdx = min(len(m.plan)-1, m.planIdx+10)
		case " ":
			if row := &m.plan[m.planIdx]; row.selectable && row.action != nil {
				row.action.Selected = !row.action.Selected
			}
		case "a":
			for i := range m.plan {
				if m.plan[i].selectable && m.plan[i].action != nil {
					m.plan[i].action.Selected = true
				}
			}
		case "n":
			for i := range m.plan {
				if m.plan[i].action != nil {
					m.plan[i].action.Selected = false
				}
			}
		case "e":
			if row := m.plan[m.planIdx]; row.action != nil &&
				row.action.Kind == core.ActionCommitPush {
				m.editReturn = stPlan
				m.editAction = row.action
				m.setInput(row.action.CommitMessage, false)
				m.state = stEditMessage
			} else {
				m.msg = "Only a commit-push item has a commit message to edit."
			}
		case "d":
			row := m.plan[m.planIdx]
			name := ""
			if row.action != nil {
				name = row.action.Name
			} else if row.blocked != nil {
				name = row.blocked.Name
			}
			if name != "" {
				return m, m.openDetail(name)
			}
		case "enter":
			return m, m.confirmPlan()
		case "esc", "q":
			m.msg = "Cancelled. Nothing was changed."
			m.state = stMenu
		}
	case stPick:
		switch key {
		case "up", "k":
			if m.pickIdx > 0 {
				m.pickIdx--
			}
		case "down", "j":
			if m.pickIdx < len(m.pick)-1 {
				m.pickIdx++
			}
		case "pgup":
			m.pickIdx = max(0, m.pickIdx-10)
		case "pgdown":
			m.pickIdx = min(len(m.pick)-1, m.pickIdx+10)
		case "enter":
			return m, m.choosePick()
		case "o", "y":
			if len(m.pick) > 0 && m.pick[m.pickIdx].gist != nil {
				url := "https://gist.github.com/" + m.pick[m.pickIdx].gist.ID
				if key == "o" {
					if err := platformOpen(url); err != nil {
						m.msg = "Could not open the browser: " + err.Error()
					} else {
						m.msg = "Opened " + url + " in your browser."
					}
				} else if err := platformClipboardWrite(url); err != nil {
					m.msg = "Could not copy the link: " + err.Error()
				} else {
					m.msg = "Copied " + url
				}
			}
		case "esc", "q":
			m.state = stMenu
		}
	case stCreateForm:
		switch key {
		case "esc":
			m.msg = "Cancelled. Nothing was changed."
			m.state = stMenu
		case "tab", "shift+tab":
			m.formFocusDesc = !m.formFocusDesc
			if m.formFocusDesc {
				m.setInput(m.formDesc, false)
			} else {
				m.formDesc = m.input
			}
		case "up", "down":
			if !m.formFocusDesc {
				m.formFocusDesc = true
				m.setInput(m.formDesc, false)
			}
		case "enter":
			if m.formFocusDesc {
				m.formDesc = m.input
			}
			a := m.createAction
			a.CreateSecret = m.formSecret
			a.CreateDesc = strings.TrimSpace(m.formDesc)
			a.CreateAsked = true
			return m, m.nextCreateForm()
		default:
			if m.formFocusDesc {
				m.handleTextKey(msg, false)
				m.formDesc = m.input
			} else if key == " " || key == "left" || key == "right" {
				m.formSecret = !m.formSecret
			}
		}
	case stDeleteConfirm:
		switch key {
		case "esc", "q", "n":
			m.msg = "Nothing deleted."
			m.state = stMenu
		case "enter":
			if !m.deleteLoaded {
				return m, nil
			}
			if (m.deleteDirty > 0 || m.deleteAhead > 0) && !m.deleteArmed {
				m.deleteArmed = true
				return m, nil
			}
			m.state = stExecuting
			m.results = nil
			m.remaining = 1
			svc, root, gist, ctx := m.svc, m.root, m.deleteGist, m.ctx
			force := m.deleteArmed
			return m, func() tea.Msg {
				message, err := svc.DeleteGist(ctx, root, gist, force)
				return deleteDoneMsg{message, err}
			}
		}
	case stChangeRoot:
		switch key {
		case "esc":
			if m.needSetup {
				m.cancel()
				return m, tea.Quit
			}
			m.msg = ""
			m.state = stMenu
		case "enter":
			return m, m.applyRoot()
		case "tab":
			m.cycleSuggestion(1)
		case "shift+tab":
			m.cycleSuggestion(-1)
		default:
			m.handleTextKey(msg, true)
		}
	case stAbout:
		switch key {
		case "esc", "q", "enter":
			m.state = stMenu
		case "pgdown", "down", "j":
			m.scroll += 3
		case "pgup", "up", "k":
			m.scroll = max(0, m.scroll-3)
		}
	case stExecuting:
		if key == "esc" {
			m.stopExecute()
		}
	case stResults:
		switch key {
		case "enter", "esc", "r":
			return m, m.startScan()
		case "q":
			m.cancel()
			return m, tea.Quit
		case "pgdown", "down", "j":
			m.scroll += 3
		case "pgup", "up", "k":
			m.scroll = max(0, m.scroll-3)
		}
	}
	return m, nil
}

func (m *Model) stopExecute() {
	if m.execStop != nil && !m.stopping {
		m.stopping = true
		m.execStop()
		m.msg = "Stopping safely: the current item is interrupted, nothing new starts. The results will show the real state."
	}
}

func (m *Model) applyRoot() tea.Cmd {
	cleaned := cleanPathInput(m.input)
	if cleaned == "" {
		m.msg = "Type or paste a folder path first, or press Tab to pick a suggestion."
		return nil
	}
	m.setInput(cleaned, false)
	root := core.ExpandFolder(cleaned)
	if err := core.ValidateRoot(root); err != nil {
		m.msg = err.Error()
		return nil
	}
	oldRoot := m.root
	changed := root != oldRoot && !m.needSetup
	if m.lock != nil && m.lock.Release == nil {
		release, notice, err := core.AcquireLock(root)
		if err != nil {
			m.msg = err.Error()
			return nil
		}
		m.lock.Release = release
		if notice != "" {
			m.msg = notice
		}
	} else if root != oldRoot && m.lock != nil {
		release, notice, err := core.AcquireLock(root)
		if err != nil {
			m.msg = err.Error()
			return nil
		}
		m.oldLockRelease = m.lock.Release
		m.lock.Release = release
		if notice != "" {
			m.msg = notice
		}
	}
	if err := core.SaveRoot(root); err != nil {
		// Roll the lock back: the root did not change, so do not
		// keep holding the new root's lock (a retry would then
		// report our own lock as another running copy).
		if m.oldLockRelease != nil {
			if m.lock != nil && m.lock.Release != nil {
				m.lock.Release()
			}
			if m.lock != nil {
				m.lock.Release = m.oldLockRelease
			}
			m.oldLockRelease = nil
		} else if m.needSetup && m.lock != nil && m.lock.Release != nil {
			m.lock.Release()
			m.lock.Release = nil
		}
		m.msg = err.Error() + " Your root was not changed."
		return nil
	}
	m.root = root
	m.needSetup = false
	if changed {
		linked := core.LinkedFolders(m.ctx, m.svc, oldRoot)
		if len(linked) > 0 {
			m.pendingOldRoot = oldRoot
			m.pendingMove = linked
			m.state = stMoveRoot
			return nil
		}
	}
	m.releaseOldLock()
	return m.startScan()
}

func (m *Model) releaseOldLock() {
	if m.oldLockRelease != nil {
		m.oldLockRelease()
		m.oldLockRelease = nil
	}
}

func (m *Model) moveRootKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q", "n":
		// Leave everything where it is; scan the new root fresh.
		m.releaseOldLock()
		m.pendingMove = nil
		return m, m.startScan()
	case "enter":
		moved, skipped, err := core.MoveLinkedFolders(
			m.ctx, m.svc, m.pendingOldRoot, m.root)
		m.releaseOldLock()
		m.pendingMove = nil
		if err != nil {
			m.results = []core.Result{{Name: "move gist folders",
				Status: "failed", Message: err.Error()}}
		} else {
			msg := fmt.Sprintf("moved %d gist folder(s) to the new root", len(moved))
			if len(skipped) > 0 {
				msg += "; skipped: " + strings.Join(skipped, ", ")
			}
			m.results = []core.Result{{Name: "move gist folders",
				Status: "ok", Message: msg}}
		}
		m.state = stResults
		return m, nil
	}
	return m, nil
}

func (m Model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Right-click pastes into text fields: mouse capture blocks
	// the terminal's own right-click paste, so service it here.
	if msg.Button == tea.MouseButtonRight && msg.Action == tea.MouseActionPress {
		switch m.state {
		case stChangeRoot:
			m.pasteFromClipboard(true)
		case stEditMessage:
			m.pasteFromClipboard(false)
		case stCreateForm:
			if m.formFocusDesc {
				m.pasteFromClipboard(false)
				m.formDesc = m.input
			}
		case stNewGist:
			if m.newFocus == 0 || m.newFocus == 3 {
				m.pasteFromClipboard(false)
				if m.newFocus == 0 {
					m.newName = m.input
				} else {
					m.newDesc = m.input
				}
			}
		}
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if m.state == stDetail {
			m.diffScroll = max(0, m.diffScroll-3)
			return m, nil
		}
		switch m.state {
		case stMenu, stAbout, stResults:
			m.scroll = max(0, m.scroll-3)
		case stPlan:
			m.planIdx = max(0, m.planIdx-1)
		case stPick:
			m.pickIdx = max(0, m.pickIdx-1)
		}
		return m, nil
	case tea.MouseButtonWheelDown:
		if m.state == stDetail {
			m.diffScroll += 3
			return m, nil
		}
		switch m.state {
		case stMenu, stAbout, stResults:
			m.scroll += 3
		case stPlan:
			m.planIdx = min(len(m.plan)-1, m.planIdx+1)
		case stPick:
			m.pickIdx = min(len(m.pick)-1, m.pickIdx+1)
		}
		return m, nil
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return m, nil
		}
		switch m.state {
		case stMenu:
			_, _, menuTop := m.menuLayout()
			row := msg.Y - menuTop - 2 // border + title
			if row >= 0 && row < len(m.menu()) {
				if row == m.menuIdx {
					return m, m.chooseMenu(row)
				}
				m.menuIdx = row
			}
		case stPlan:
			tops := m.planRowTops()
			for i, top := range tops {
				next := m.height
				if i+1 < len(tops) {
					next = tops[i+1]
				}
				if msg.Y >= top && msg.Y < next {
					if i == m.planIdx {
						if r := &m.plan[i]; r.selectable && r.action != nil {
							r.action.Selected = !r.action.Selected
						}
					} else {
						m.planIdx = i
					}
					break
				}
			}
		case stPick:
			tops := m.pickRowTops()
			for i, top := range tops {
				next := m.height
				if i+1 < len(tops) {
					next = tops[i+1]
				}
				if msg.Y >= top && msg.Y < next {
					if i == m.pickIdx {
						return m, m.choosePick()
					}
					m.pickIdx = i
					break
				}
			}
		}
	}
	return m, nil
}

// wrapLine word-wraps one plain-text line, keeping leading indent.
func wrapLine(line string, width int) []string {
	if width < 20 {
		width = 20
	}
	if len([]rune(line)) <= width {
		return []string{line}
	}
	indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
	var tokens []string
	rest := strings.TrimLeft(line, " ")
	for rest != "" {
		i := strings.Index(rest, " ")
		if i < 0 {
			tokens = append(tokens, rest)
			break
		}
		j := i
		for j < len(rest) && rest[j] == ' ' {
			j++
		}
		tokens = append(tokens, rest[:j])
		rest = rest[j:]
	}
	var out []string
	cur := indent
	for _, tok := range tokens {
		word := strings.TrimRight(tok, " ")
		if cur != indent && len([]rune(cur))+len([]rune(word)) > width {
			// A single over-long word is hard-split so nothing is cut.
			for len([]rune(word)) > width-len([]rune(indent))-2 {
				room := width - len([]rune(indent)) - 2
				out = append(out, strings.TrimRight(cur, " "))
				r := []rune(word)
				out = append(out, indent+"  "+string(r[:room]))
				word = string(r[room:])
				cur = indent + "  "
			}
			if cur == indent || strings.TrimSpace(cur) == "" {
				cur = indent + "  " + word
			} else {
				out = append(out, strings.TrimRight(cur, " "))
				cur = indent + "  " + tok
			}
		} else {
			cur += tok
		}
	}
	return append(out, strings.TrimRight(cur, " "))
}

func wrapLines(lines []string, width int) []string {
	var out []string
	for _, l := range lines {
		out = append(out, wrapLine(l, width)...)
	}
	return out
}

// openDetail loads the per-gist page asynchronously.
func (m *Model) openDetail(name string) tea.Cmd {
	m.detailReturn = m.state
	m.state = stLoading
	m.progress.set("Loading gist details")
	svc, root, scan, ctx := m.svc, m.root, m.scan, m.ctx
	return tea.Batch(func() tea.Msg {
		return detailMsg{svc.Detail(ctx, root, name, scan)}
	}, tickCmd())
}

func (m Model) diffCmd() tea.Cmd {
	if m.detail == nil || m.detail.Path == "" || len(m.detail.Changes) == 0 {
		return nil
	}
	file := m.detail.Changes[m.detailIdx].Path
	svc, path, ctx := m.svc, m.detail.Path, m.ctx
	return func() tea.Msg {
		return diffMsg{file, svc.Diff(ctx, path, file)}
	}
}

func (m *Model) detailAction(kind core.ActionKind) *core.Action {
	if m.scan == nil || m.detail == nil {
		return nil
	}
	for _, a := range m.scan.Actions {
		if a.Name == m.detail.Name && a.Kind == kind {
			return a
		}
	}
	return nil
}

// detailPlan opens the confirm plan for the detail page's gist,
// optionally only one action kind.
func (m *Model) detailPlan(onlyKind core.ActionKind) tea.Cmd {
	var actions []*core.Action
	var blocked []core.Blocked
	for _, a := range m.scan.Actions {
		if a.Name != m.detail.Name {
			continue
		}
		if onlyKind != "" && a.Kind != onlyKind {
			continue
		}
		if a.Kind == core.ActionCommitPush {
			// Apply ticked files + edited message from the detail page.
			var ticked []string
			for _, c := range m.detail.Changes {
				if m.detailTicked[c.Path] {
					ticked = append(ticked, c.Path)
				}
			}
			if len(ticked) == 0 {
				m.msg = "No files are ticked, so there is nothing to commit. Tick at least one file with Space."
				return nil
			}
			if len(ticked) < len(m.detail.Changes) {
				a.CommitFiles = ticked
			} else {
				a.CommitFiles = nil
			}
			if m.commitMsg != "" {
				a.CommitMessage = m.commitMsg
			}
		}
		a.Selected = true
		actions = append(actions, a)
	}
	for _, b := range m.scan.Blocked {
		if b.Name == m.detail.Name {
			blocked = append(blocked, b)
		}
	}
	if len(actions) == 0 {
		m.msg = "Nothing to do for " + m.detail.Name + " right now. " + m.detail.State + "."
		return nil
	}
	m.openPlan("Confirm — "+m.detail.Name, actions, blocked)
	return nil
}

func (m *Model) detailKey(key string, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.detail
	if d == nil {
		m.state = stMenu
		return m, nil
	}
	switch key {
	case "esc", "q":
		if m.detailReturn == stPlan {
			m.state = stPlan
		} else {
			m.state = stMenu
		}
	case "tab":
		m.detailFocusDiff = !m.detailFocusDiff
	case "up", "k":
		if m.detailFocusDiff {
			m.diffScroll = max(0, m.diffScroll-1)
		} else if m.detailIdx > 0 {
			m.detailIdx--
			return m, m.diffCmd()
		}
	case "down", "j":
		if m.detailFocusDiff {
			m.diffScroll++
		} else if m.detailIdx < len(d.Changes)-1 {
			m.detailIdx++
			return m, m.diffCmd()
		}
	case "pgup":
		m.diffScroll = max(0, m.diffScroll-10)
	case "pgdown":
		m.diffScroll += 10
	case " ":
		if len(d.Changes) > 0 {
			p := d.Changes[m.detailIdx].Path
			m.detailTicked[p] = !m.detailTicked[p]
		}
	case "e":
		if m.detailAction(core.ActionCommitPush) != nil {
			m.editReturn = stDetail
			m.editAction = nil
			m.setInput(m.commitMsg, false)
			m.state = stEditMessage
		} else {
			m.msg = "No commit is waiting for this gist, so there is no commit message to edit."
		}
	case "s":
		return m, m.detailPlan("")
	case "p":
		if m.detailAction(core.ActionPull) == nil {
			m.msg = "Nothing to pull: GitHub has no newer commits for this gist, or it is blocked (see the state above)."
			return m, nil
		}
		return m, m.detailPlan(core.ActionPull)
	case "u":
		if m.detailAction(core.ActionCommitPush) == nil &&
			m.detailAction(core.ActionPush) == nil {
			m.msg = "Nothing to push: no local changes or unpushed commits for this gist."
			return m, nil
		}
		if a := m.detailAction(core.ActionCommitPush); a != nil {
			return m, m.detailPlan(core.ActionCommitPush)
		}
		return m, m.detailPlan(core.ActionPush)
	case "c":
		if a := m.detailAction(core.ActionCreate); a != nil {
			m.pendingPlan = []*core.Action{a}
			m.createQueue = []*core.Action{a}
			return m, m.nextCreateForm()
		}
		m.msg = "This gist already exists on GitHub, so there is nothing to create."
	case "x":
		if d.Gist == nil || d.Gist.ID == "" {
			m.msg = "This folder is not linked to a gist on GitHub, so there is nothing to delete there."
			return m, nil
		}
		m.deleteGist = d.Gist
		m.deleteLoaded = false
		m.deleteArmed = false
		m.state = stDeleteConfirm
		svc, root, gist, ctx := m.svc, m.root, d.Gist, m.ctx
		return m, func() tea.Msg {
			folder, dirty, ahead, exists := svc.LocalDeleteState(ctx, root, gist)
			return deleteStateMsg{folder, dirty, ahead, exists}
		}
	case "o":
		if d.Gist == nil || d.Gist.ID == "" {
			m.msg = "This folder is not on GitHub yet, so there is no page to open."
		} else if err := platformOpen("https://gist.github.com/" + d.Gist.ID); err != nil {
			m.msg = "Could not open the browser: " + err.Error()
		} else {
			m.msg = "Opened the gist in your browser."
		}
	case "y":
		if d.Gist == nil || d.Gist.ID == "" {
			m.msg = "This folder is not on GitHub yet, so there is no link to copy."
		} else if err := platformClipboardWrite("https://gist.github.com/" + d.Gist.ID); err != nil {
			m.msg = "Could not copy the link: " + err.Error()
		} else {
			m.msg = "Copied https://gist.github.com/" + d.Gist.ID
		}
	case "f":
		if d.Path == "" {
			m.msg = "This gist has no local folder yet. Sync it to download it first."
		} else if err := platformOpen(d.Path); err != nil {
			m.msg = "Could not open the folder: " + err.Error()
		} else {
			m.msg = "Opened " + d.Path + " in your file manager."
		}
	case "r":
		return m, m.openDetail(d.Name)
	}
	return m, nil
}

func (m *Model) editMessageKey(key string, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.state = m.editReturn
	case "enter":
		text := strings.TrimSpace(m.input)
		if text == "" {
			m.msg = "The commit message cannot be empty; the shown message stays."
			m.state = m.editReturn
			return m, nil
		}
		if m.editAction != nil {
			m.editAction.CommitMessage = text
			// Keep the plan detail line honest.
			for i, line := range m.editAction.Detail {
				if strings.HasPrefix(line, "commit message:") {
					m.editAction.Detail[i] = "commit message: " + text
				}
			}
		} else {
			m.commitMsg = text
		}
		m.state = m.editReturn
	default:
		m.handleTextKey(msg, false)
	}
	return m, nil
}

// --- Guided new-gist form ---

func (m *Model) openNewGist() {
	m.newName, m.newDesc = "", ""
	m.newFA, m.newEN = true, true
	m.newSecret = true
	m.newFocus = 0
	m.msg = ""
	m.setInput("", false)
	m.state = stNewGist
}

func (m Model) newGistProblem() string {
	name := strings.TrimSpace(m.newName)
	if reason := core.ValidGistName(name); reason != "" {
		return reason
	}
	if entries, err := os.ReadDir(m.root); err == nil {
		for _, e := range entries {
			if strings.EqualFold(e.Name(), name) {
				return "a folder named " + e.Name() + " already exists in the root"
			}
		}
	}
	if !m.newFA && !m.newEN {
		return "choose at least one language file (fa or en)"
	}
	return ""
}

func (m *Model) newGistKey(key string, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	syncField := func() {
		if m.newFocus == 0 {
			m.newName = m.input
		} else if m.newFocus == 3 {
			m.newDesc = m.input
		}
	}
	switch key {
	case "esc":
		m.msg = "Cancelled. Nothing was created."
		m.state = stMenu
		return m, nil
	case "tab", "down":
		syncField()
		m.newFocus = (m.newFocus + 1) % 4
	case "shift+tab", "up":
		syncField()
		m.newFocus = (m.newFocus + 3) % 4
	case "enter":
		syncField()
		if m.newFocus < 3 {
			m.newFocus++
			break
		}
		if problem := m.newGistProblem(); problem != "" {
			m.msg = "Not yet: " + problem + "."
			return m, nil
		}
		var langs []string
		if m.newFA {
			langs = append(langs, "fa")
		}
		if m.newEN {
			langs = append(langs, "en")
		}
		folder, err := core.CreateStarterFolder(m.root, strings.TrimSpace(m.newName), langs)
		if err != nil {
			m.msg = err.Error()
			return m, nil
		}
		m.newFolder = folder
		m.msg = ""
		m.state = stNewGistDone
		return m, nil
	default:
		switch m.newFocus {
		case 0, 3:
			m.handleTextKey(msg, false)
			syncField()
		case 1:
			if key == "f" || key == "left" {
				m.newFA = !m.newFA
			} else if key == "e" || key == "right" {
				m.newEN = !m.newEN
			} else if key == " " {
				m.newFA, m.newEN = !m.newFA, !m.newEN
			}
		case 2:
			if key == " " || key == "left" || key == "right" {
				m.newSecret = !m.newSecret
			}
		}
		return m, nil
	}
	if m.newFocus == 0 {
		m.setInput(m.newName, false)
	} else if m.newFocus == 3 {
		m.setInput(m.newDesc, false)
	}
	return m, nil
}

func (m *Model) newGistDoneKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "o": // open starter file in the default editor
		name := strings.TrimSpace(m.newName)
		lang := "en"
		if m.newFA {
			lang = "fa"
		}
		file := filepath.Join(m.newFolder, name+"-"+lang+".md")
		if err := platformOpen(file); err != nil {
			m.msg = "Could not open " + file + ": " + err.Error()
		} else {
			m.msg = "Opened " + filepath.Base(file) + " — write your gist, save, then press c here to publish it."
		}
	case "c": // create on GitHub now (explicit confirmation)
		if m.scan == nil || !m.scan.GitHubOK {
			m.msg = "GitHub could not be checked, so the gist cannot be created yet. The folder is saved; fix the report problem, rescan with r, then Create new gist."
			return m, nil
		}
		m.pendingNew = strings.TrimSpace(m.newName)
		return m, m.startScan()
	case "enter", "esc", "q":
		m.msg = strings.TrimSpace(m.newName) + "/ is saved in the root. Publish it any time with Create new gist."
		return m, m.startScan()
	}
	return m, nil
}
