package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/gist-sync/internal/core"
)

// Plain ANSI palette (bright variants), same approach as sync-all:
// no terminal color queries, readable on dark and light terminals.
var (
	accent  = lipgloss.Color("12")
	cyan    = lipgloss.Color("14")
	green   = lipgloss.Color("10")
	yellow  = lipgloss.Color("11")
	red     = lipgloss.Color("9")
	magenta = lipgloss.Color("13")
	borderC = lipgloss.Color("8")
	dimC    = lipgloss.Color("7")
	textC   = lipgloss.Color("15")
	selBg   = lipgloss.Color("4")
)

func st(c lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(c)
}
func boldSt(c lipgloss.TerminalColor) lipgloss.Style { return st(c).Bold(true) }

var (
	titleStyle = boldSt(textC)
	dimStyle   = st(dimC)
	errStyle   = boldSt(red)
)

// panel renders a rounded-border window of exactly totalWidth columns.
func panel(title string, titleColor lipgloss.TerminalColor, body []string, totalWidth int) string {
	if totalWidth < 24 {
		totalWidth = 24
	}
	lines := body
	if title != "" {
		lines = append([]string{boldSt(titleColor).Render(title)}, body...)
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(titleColor).
		Padding(0, 1).
		Width(totalWidth - 2).
		Render(strings.Join(lines, "\n"))
}

func keyChip(key, label string) string {
	return boldSt(accent).Render("["+key+"]") + " " + st(textC).Render(label)
}

func footer(width int, chips ...string) string {
	var lines []string
	cur := ""
	for _, c := range chips {
		if cur == "" {
			cur = c
		} else if lipgloss.Width(cur)+3+lipgloss.Width(c) > width {
			lines = append(lines, cur)
			cur = c
		} else {
			cur += "   " + c
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width < 1 {
		return ""
	}
	return string(r[:width-1]) + "…"
}

func (m Model) View() string {
	if m.width < 50 || m.height < 15 {
		return panel("gist-sync", accent, []string{
			"This window is too small to show gist-sync safely.",
			"Make the terminal bigger (at least 50x15), or press q to quit.",
		}, max(m.width, 24)) + "\n" + footer(m.width, keyChip("q", "quit"))
	}
	var v string
	switch m.state {
	case stScanning:
		v = m.scanView()
	case stChangeRoot:
		v = m.rootView()
	case stPlan:
		v = m.planView()
	case stPick:
		v = m.pickView()
	case stCreateForm:
		v = m.createFormView()
	case stNewGist:
		v = m.newGistView()
	case stNewGistDone:
		v = m.newGistDoneView()
	case stDeleteConfirm:
		v = m.deleteView()
	case stAbout:
		v = m.aboutView()
	case stDetail:
		v = m.detailView()
	case stEditMessage:
		v = m.editMessageView()
	case stMoveRoot:
		v = m.moveRootView()
	case stLoading:
		v = m.loadingView()
	case stExecuting, stResults:
		v = m.resultsView()
	default:
		v = m.menuView()
	}
	lines := strings.Split(v, "\n")
	if len(lines) > m.height {
		lines = append(lines[:m.height-1], lines[len(lines)-1])
		v = strings.Join(lines, "\n")
	}
	return v
}

func (m Model) header() string {
	w := m.width
	inner := w - 4
	left := boldSt(accent).Render("◆ gist-sync") + "  " +
		dimStyle.Render("gists root:") + " " + boldSt(textC).Render(m.root)
	var right string
	if m.width >= 75 && m.scan != nil {
		if m.scan.GitHubOK {
			right = dimStyle.Render("GitHub:") + " " + boldSt(cyan).Render(m.scan.Account) +
				dimStyle.Render(fmt.Sprintf(" · %d gists", len(m.scan.Gists)))
		} else {
			right = boldSt(yellow).Render("⚠ GitHub not checked")
		}
	}
	if lipgloss.Width(left) > inner {
		left = truncate("◆ gist-sync  gists root: "+m.root, inner)
	}
	line1 := left
	if right != "" && lipgloss.Width(left)+2+lipgloss.Width(right) <= inner {
		line1 = left + strings.Repeat(" ", inner-lipgloss.Width(left)-lipgloss.Width(right)) + right
	} else if right != "" {
		line1 = left + "\n" + right
	}
	body := []string{line1}
	if m.scan != nil && m.height >= 22 {
		body = append(body, m.summaryChips(inner))
	}
	return panel("", accent, body, w)
}

func (m Model) summaryChips(width int) string {
	s := m.scan
	ready, clones := 0, 0
	for _, a := range s.Actions {
		ready++
		if a.Kind == core.ActionClone {
			clones++
		}
	}
	chip := func(icon string, c lipgloss.TerminalColor, n int, label string) string {
		return boldSt(c).Render(fmt.Sprintf("%s %d", icon, n)) + " " + dimStyle.Render(label)
	}
	if width < 70 {
		return boldSt(green).Render(fmt.Sprintf("✓%d up", len(s.UpToDate))) +
			dimStyle.Render(" · ") + boldSt(green).Render(fmt.Sprintf("⇅%d ready", ready)) +
			dimStyle.Render(" · ") + boldSt(cyan).Render(fmt.Sprintf("+%d missing", clones)) +
			dimStyle.Render(" · ") + boldSt(yellow).Render(fmt.Sprintf("!%d check", len(s.Blocked)))
	}
	parts := []string{
		chip("✓", green, len(s.UpToDate), "up to date"),
		chip("⇅", green, ready, "ready"),
		chip("+", cyan, clones, "missing"),
		chip("!", yellow, len(s.Blocked), "attention"),
	}
	joined := strings.Join(parts, dimStyle.Render("  ·  "))
	if lipgloss.Width(joined) > width {
		joined = strings.Join(parts[:2], dimStyle.Render("  ·  ")) + "\n" +
			strings.Join(parts[2:], dimStyle.Render("  ·  "))
	}
	return joined
}

var scanSteps = []string{
	"Asking GitHub which gists your account owns (public and secret)",
	"Looking at the gist folders on this computer",
	"Checking each folder for local changes, updates on GitHub and problems (fetch only; nothing changes)",
	"Building the report",
}

func (m Model) scanView() string {
	w := min(m.width, 84)
	inner := w - 4
	lines := []string{
		boldSt(accent).Render(m.spinner()) + " " + titleStyle.Render("Checking your gists — please wait…"),
		"",
		dimStyle.Render("Gists root:") + " " + boldSt(textC).Render(m.root),
		"",
		"Right now gist-sync is:",
	}
	current := m.progress.get()
	currentIdx := -1
	for i, step := range scanSteps {
		if step == current {
			currentIdx = i
		}
	}
	for i, step := range scanSteps {
		mark := fmt.Sprintf("%d.", i+1)
		color := cyan
		if currentIdx >= 0 && i < currentIdx {
			mark = "✓"
			color = green
		} else if i == currentIdx {
			mark = m.spinner()
			color = accent
		}
		for j, l := range wrapLine(step, inner-5) {
			if j == 0 {
				lines = append(lines, "  "+boldSt(color).Render(mark)+" "+l)
			} else {
				lines = append(lines, "     "+l)
			}
		}
	}
	lines = append(lines, "")
	for _, l := range wrapLine("This is only a check: nothing is downloaded, updated or changed until you see the report and confirm a plan yourself.", inner) {
		lines = append(lines, st(green).Render(l))
	}
	box := panel("◆ gist-sync", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("q", "quit"))
}

func (m Model) rootView() string {
	w := min(m.width, 84)
	inner := w - 4
	var lines []string
	intro := "The current root is filled in below. Press Enter to keep it, Tab for other suggestions, or type/paste another path (Ctrl+V works)."
	if m.needSetup {
		intro = "Welcome to gist-sync. A suggested root folder is already filled in below — just press Enter to use it. Each gist will live in its own folder inside it, with files named <folder>-fa.md and/or <folder>-en.md. Or press Tab for other suggestions, or type/paste your own path (Ctrl+V works)."
	}
	lines = append(lines, wrapLine(intro, inner)...)
	lines = append(lines, "")
	input := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).
		Padding(0, 1).Width(inner - 2).Render(m.renderInput(inner - 6))
	lines = append(lines, strings.Split(input, "\n")...)
	if len(m.suggestions) > 1 {
		lines = append(lines, dimStyle.Render("Suggestions (Tab to cycle):"))
		for i, s := range m.suggestions {
			mark := "  "
			style := dimStyle
			if i == m.suggestIdx && cleanPathInput(m.input) == s.path {
				mark = "❯ "
				style = boldSt(cyan)
			}
			lines = append(lines, style.Render(truncate(mark+s.path+"  ("+s.label+")", inner)))
		}
	}
	lines = append(lines, "")
	if cleanPathInput(m.input) == "" {
		lines = append(lines, errStyle.Render("⚠ Type or paste a folder path, or press Tab to pick a suggestion."))
	} else if status, err := core.CheckRoot(core.ExpandFolder(cleanPathInput(m.input))); err != nil {
		for _, l := range wrapLine("⚠ "+err.Error(), inner) {
			lines = append(lines, errStyle.Render(l))
		}
	} else {
		for _, l := range wrapLine("✓ "+status, inner) {
			lines = append(lines, st(green).Render(l))
		}
	}
	if !m.needSetup {
		lines = append(lines, "")
		for _, l := range wrapLine("Changing the root moves and deletes nothing by itself: existing gist folders stay where they are and the new root is scanned fresh. Afterwards you may choose to move linked gist folders over.", inner) {
			lines = append(lines, dimStyle.Render(l))
		}
	}
	if m.msg != "" {
		lines = append(lines, "")
		for _, l := range wrapLine(m.msg, inner) {
			lines = append(lines, errStyle.Render(l))
		}
	}
	box := panel("Gists root folder", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("Enter", "save + scan"), keyChip("Tab", "suggestions"),
		keyChip("Ctrl+V", "paste"), keyChip("Esc", "back"))
}

// reportLines builds the colored section panels as scrollable lines.
func (m Model) reportLines() []string {
	s := m.scan
	inner := m.width - 4
	bodyW := inner - 4
	var out []string
	add := func(str string) { out = append(out, strings.Split(str, "\n")...) }
	section := func(title string, c lipgloss.TerminalColor, body []string) {
		if len(body) == 0 {
			return
		}
		add(panel(title, c, body, inner))
	}
	if !s.GitHubOK {
		var body []string
		for _, l := range []string{
			"Warning: GitHub could not be checked. " + s.GitHubErr,
			"The list below only shows what is on this computer. Anything that needs GitHub is unknown — it is NOT confirmed up to date. Nothing was changed.",
			"Fix the problem above, then choose Refresh report.",
		} {
			body = append(body, wrapLine(l, bodyW)...)
		}
		section("⚠ GitHub not checked", yellow, body)
	}
	var ready []string
	for _, a := range s.Actions {
		icon, color := "⇅", green
		if a.Kind == core.ActionClone {
			icon, color = "+", cyan
		} else if a.Kind == core.ActionCreate {
			icon, color = "✚", magenta
		}
		ready = append(ready, wrapLines([]string{
			boldSt(color).Render(icon) + " " + a.Label(),
		}, bodyW)...)
		for _, d := range a.Detail {
			for _, l := range wrapLine("    - "+d, bodyW) {
				ready = append(ready, dimStyle.Render(l))
			}
		}
	}
	section(fmt.Sprintf("⇅ Ready — safe actions waiting for your confirmation (%d)", len(s.Actions)), green, ready)

	var blocked []string
	for _, b := range s.Blocked {
		blocked = append(blocked, wrapLine(boldSt(yellow).Render("!")+" "+b.Name, bodyW)...)
		for _, r := range b.Reasons {
			blocked = append(blocked, wrapLine("    "+r, bodyW)...)
		}
	}
	section(fmt.Sprintf("! Needs your attention — gist-sync will not touch these (%d)", len(s.Blocked)), yellow, blocked)

	if len(s.Notes) > 0 {
		var notes []string
		for _, n := range s.Notes {
			notes = append(notes, wrapLine("· "+n, bodyW)...)
		}
		section("Notes", dimC, notes)
	}
	if len(s.UpToDate) > 0 {
		body := wrapLine(strings.Join(s.UpToDate, ", "), bodyW)
		for i := range body {
			body[i] = dimStyle.Render(body[i])
		}
		section(fmt.Sprintf("✓ Already up to date — nothing to do (%d)", len(s.UpToDate)), green, body)
	}
	if len(out) == 0 {
		section("Report", accent, wrapLine("Nothing here yet. Choose Create new gist after adding a folder, or Refresh report.", bodyW))
	}
	return out
}

func (m Model) menuLayout() (headerH, reportH, menuTop int) {
	headerH = lipgloss.Height(m.header())
	if m.height < 22 {
		return headerH, 1, headerH + 1
	}
	menuH := len(m.menu()) + 3
	msgH := 0
	if m.msg != "" {
		msgH = len(wrapLine(m.msg, m.width-4))
	}
	footH := lipgloss.Height(m.menuFooter())
	reportH = m.height - headerH - menuH - msgH - footH
	if m.scan != nil {
		// Size the report to its content: no empty void pushing
		// the menu to the bottom when everything is up to date.
		if needed := len(m.reportLines()) + 2; needed < reportH {
			reportH = needed
		}
	}
	if reportH < 3 {
		reportH = 3
	}
	menuTop = headerH + reportH + msgH
	return
}

func (m Model) menuFooter() string {
	if m.height < 22 {
		return footer(m.width, keyChip("↑↓", "choose"), keyChip("Enter", "open"), keyChip("q", "quit"))
	}
	return footer(m.width,
		keyChip("↑↓", "choose"), keyChip("1-9", "jump"), keyChip("Enter", "open"),
		keyChip("r", "rescan"), keyChip("wheel/PgDn", "scroll report"), keyChip("q", "quit"))
}

func (m Model) menuView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	_, reportH, _ := m.menuLayout()
	innerH := reportH - 2
	if m.height < 22 {
		if m.scan != nil {
			b.WriteString(m.summaryChips(m.width) + "\n")
		} else {
			b.WriteString(dimStyle.Render("Make the window taller to see the full report.") + "\n")
		}
	} else if m.scan != nil {
		lines := m.reportLines()
		start := min(m.scroll, max(0, len(lines)-innerH))
		end := min(len(lines), start+innerH)
		body := append([]string{}, lines[start:end]...)
		if end < len(lines) && len(body) == innerH && innerH > 0 {
			body[innerH-1] = dimStyle.Render(fmt.Sprintf("… %d more lines below — press PgDn or scroll", len(lines)-end))
		}
		for len(body) < innerH {
			body = append(body, "")
		}
		b.WriteString(panel("", borderC, body[:innerH], m.width) + "\n")
	}
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width-4) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	var rows []string
	for i, item := range m.menu() {
		rows = append(rows, m.menuRow(i, item))
	}
	b.WriteString(panel("What do you want to do?", accent, rows, m.width) + "\n")
	b.WriteString(m.menuFooter())
	return b.String()
}

func (m Model) menuRow(i int, item menuItem) string {
	inner := m.width - 4
	num := fmt.Sprintf("[%d]", i+1)
	if i == len(m.menu())-1 {
		num = "[0]"
	}
	arrow := "  "
	if i == m.menuIdx {
		arrow = "❯ "
	}
	title := fmt.Sprintf("%-16s", item.title)
	plain := arrow + num + " " + title + " " + item.desc
	if lipgloss.Width(plain) > inner {
		plain = truncate(plain, inner)
	}
	if i == m.menuIdx && item.enabled {
		return lipgloss.NewStyle().Background(selBg).Foreground(textC).Bold(true).
			Width(inner).Render(plain)
	}
	if !item.enabled {
		// Clearly unavailable (dim, no highlight bar) but aligned
		// exactly like every other row; desc says why in plain words.
		return dimStyle.Render(plain)
	}
	return arrow + boldSt(accent).Render(num) + " " + boldSt(textC).Render(title) + " " + dimStyle.Render(item.desc)
}

// planRowLines renders each plan row as wrapped lines (pure layout,
// shared by View and mouse).
func (m Model) planRowLines() [][]string {
	inner := m.width - 4
	var rows [][]string
	for i, row := range m.plan {
		var head string
		if row.action != nil {
			box := "[ ]"
			boxColor := dimC
			if row.action.Selected {
				box, boxColor = "[x]", green
			}
			if !row.selectable {
				box, boxColor = "[-]", red
			}
			head = boldSt(boxColor).Render(box) + " " + row.action.Label()
		} else {
			head = boldSt(red).Render("[-]") + " " + row.blocked.Name + ": will not be touched"
		}
		lines := wrapLine(head, inner)
		if row.action != nil {
			for _, d := range row.action.Detail {
				for _, l := range wrapLine("      - "+d, inner) {
					lines = append(lines, dimStyle.Render(l))
				}
			}
		}
		if row.note != "" {
			for _, l := range wrapLine("      "+row.note, inner) {
				lines = append(lines, st(yellow).Render(l))
			}
		}
		if i == m.planIdx {
			for j := range lines {
				lines[j] = lipgloss.NewStyle().Background(selBg).Foreground(textC).
					Width(inner).Render(truncate(stripANSI(lines[j]), inner))
			}
			lines[0] = lipgloss.NewStyle().Background(selBg).Foreground(textC).Bold(true).
				Width(inner).Render(truncate("❯ "+stripANSI(lines[0]), inner))
		}
		rows = append(rows, lines)
	}
	return rows
}

func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// planWindow returns the first visible row index and body height.
func (m Model) planWindow(rows [][]string) (start, avail int) {
	headerH := lipgloss.Height(m.header())
	footH := 2
	avail = m.height - headerH - footH - 3 // panel border+title
	if m.msg != "" {
		avail -= len(wrapLine(m.msg, m.width))
	}
	if avail < 3 {
		avail = 3
	}
	used := 0
	start = 0
	for i, lines := range rows {
		if i <= m.planIdx {
			used += len(lines)
			for used > avail && start < i {
				used -= len(rows[start])
				start++
			}
		}
	}
	return start, avail
}

func (m Model) planRowTops() []int {
	rows := m.planRowLines()
	start, _ := m.planWindow(rows)
	headerH := lipgloss.Height(m.header())
	top := headerH + 2 // panel border + title
	tops := make([]int, len(rows))
	for i := range rows {
		if i < start {
			tops[i] = -1000
			continue
		}
		tops[i] = top
		top += len(rows[i])
	}
	return tops
}

func (m Model) planView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	rows := m.planRowLines()
	start, avail := m.planWindow(rows)
	var body []string
	for i := start; i < len(rows) && len(body) < avail; i++ {
		body = append(body, rows[i]...)
	}
	if len(body) > avail {
		body = body[:avail]
	}
	for len(body) < avail {
		body = append(body, "")
	}
	b.WriteString(panel(m.planTitle, accent, body, m.width) + "\n")
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	confirm := lipgloss.NewStyle().Background(lipgloss.Color("2")).Foreground(textC).
		Bold(true).Render(" Enter  CONFIRM and run ticked items ")
	b.WriteString(footer(m.width,
		keyChip("Space", "tick/untick"), keyChip("a", "all"), keyChip("n", "none"), keyChip("e", "message"), keyChip("d", "details"),
		confirm, keyChip("Esc", "back, change nothing")))
	return b.String()
}

func (m Model) pickRowLines() [][]string {
	inner := m.width - 4
	var rows [][]string
	for i, row := range m.pick {
		head := row.title
		if row.desc != "" {
			head += "  —  " + row.desc
		}
		lines := wrapLine(head, inner)
		if i == m.pickIdx {
			for j := range lines {
				prefix := "  "
				if j == 0 {
					prefix = "❯ "
				}
				lines[j] = lipgloss.NewStyle().Background(selBg).Foreground(textC).
					Bold(j == 0).Width(inner).Render(truncate(prefix+lines[j], inner))
			}
		}
		rows = append(rows, lines)
	}
	if len(rows) == 0 {
		rows = append(rows, []string{dimStyle.Render("Nothing to pick here.")})
	}
	return rows
}

func (m Model) pickWindow(rows [][]string) (start, avail int) {
	headerH := lipgloss.Height(m.header())
	avail = m.height - headerH - 3
	if avail < 3 {
		avail = 3
	}
	used := 0
	for i, lines := range rows {
		if i <= m.pickIdx {
			used += len(lines)
			for used > avail && start < i {
				used -= len(rows[start])
				start++
			}
		}
	}
	return start, avail
}

func (m Model) pickRowTops() []int {
	rows := m.pickRowLines()
	start, _ := m.pickWindow(rows)
	headerH := lipgloss.Height(m.header())
	top := headerH + 2
	tops := make([]int, len(m.pick))
	for i := range tops {
		if i < start || i >= len(rows) {
			tops[i] = -1000
			continue
		}
		tops[i] = top
		top += len(rows[i])
	}
	return tops
}

func (m Model) pickView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	rows := m.pickRowLines()
	start, avail := m.pickWindow(rows)
	var body []string
	for i := start; i < len(rows) && len(body) < avail; i++ {
		body = append(body, rows[i]...)
	}
	if len(body) > avail {
		body = body[:avail]
	}
	for len(body) < avail {
		body = append(body, "")
	}
	b.WriteString(panel(m.pickTitle, accent, body, m.width) + "\n")
	chips := []string{keyChip("↑↓", "choose"), keyChip("Enter", "open")}
	if len(m.pick) > 0 && m.pick[m.pickIdx].gist != nil {
		chips = append(chips, keyChip("o", "open in browser"), keyChip("y", "copy link"))
	}
	chips = append(chips, keyChip("Esc", "back"))
	b.WriteString(footer(m.width, chips...))
	return b.String()
}

func (m Model) createFormView() string {
	w := min(m.width, 84)
	inner := w - 4
	a := m.createAction
	vis := "secret (only people with the link can see it)"
	if !m.formSecret {
		vis = "public (listed on your GitHub profile)"
	}
	visLine := "Visibility: " + vis
	descShown := truncate(m.formDesc, max(10, inner-38))
	if m.formFocusDesc {
		descShown = m.renderInput(max(10, inner-38))
	}
	descLine := "Description (English, optional): " + descShown
	if !m.formFocusDesc {
		visLine = "❯ " + visLine + "   [Space] switch"
		descLine = "  " + descLine
	} else {
		visLine = "  " + visLine
		descLine = "❯ " + descLine
	}
	lines := []string{
		"Create a new gist from " + boldSt(textC).Render(a.Name+"/"),
		"",
	}
	lines = append(lines, wrapLine(visLine, inner)...)
	lines = append(lines, "")
	lines = append(lines, wrapLine(descLine, inner)...)
	lines = append(lines, "")
	for _, l := range wrapLine("The folder is moved aside, the gist is created on GitHub, then cloned back under the same name. If anything fails, your folder is restored.", inner) {
		lines = append(lines, dimStyle.Render(l))
	}
	box := panel("Create new gist", magenta, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width,
		keyChip("Tab", "switch field"), keyChip("Space", "public/secret"), keyChip("Ctrl+V", "paste"),
		keyChip("Enter", "create"), keyChip("Esc", "cancel"))
}

func (m Model) deleteView() string {
	w := min(m.width, 84)
	inner := w - 4
	g := m.deleteGist
	var lines []string
	lines = append(lines, wrapLine("Delete this gist from GitHub?", inner)...)
	lines = append(lines, "")
	lines = append(lines, "  "+boldSt(textC).Render(core.FolderNameForGist(g))+
		dimStyle.Render(fmt.Sprintf("  [%s]", g.Visibility())))
	lines = append(lines, "  "+dimStyle.Render("https://gist.github.com/"+g.ID))
	lines = append(lines, "")
	if !m.deleteLoaded {
		lines = append(lines, boldSt(accent).Render(m.spinner())+" Checking the local folder…")
	} else if m.deleteExists {
		lines = append(lines, wrapLine(fmt.Sprintf(
			"Local folder %s/ will also be removed.", filepath.Base(m.deleteFolder)), inner)...)
		if m.deleteDirty > 0 || m.deleteAhead > 0 {
			lines = append(lines, "")
			for _, l := range wrapLine(fmt.Sprintf(
				"⚠ That folder has %d uncommitted change(s) and %d unpushed commit(s) that exist nowhere else. Deleting removes them forever.",
				m.deleteDirty, m.deleteAhead), inner) {
				lines = append(lines, errStyle.Render(l))
			}
			if m.deleteArmed {
				lines = append(lines, "")
				lines = append(lines, errStyle.Render("Press Enter again to delete the gist AND this local folder anyway."))
			}
		}
	} else {
		lines = append(lines, "No local folder for this gist.")
	}
	box := panel("Delete a gist", red, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width,
		keyChip("Enter", "delete"), keyChip("Esc", "keep it, go back"))
}

func (m Model) aboutView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	inner := m.width - 4
	ready, blocked, up := 0, 0, 0
	account := "not checked"
	if m.scan != nil {
		ready, blocked, up = len(m.scan.Actions), len(m.scan.Blocked), len(m.scan.UpToDate)
		if m.scan.GitHubOK {
			account = m.scan.Account
		}
	}
	lines := []string{
		boldSt(accent).Render("gist-sync " + m.version),
		"",
		"Root:    " + m.root,
		"GitHub:  " + account,
		fmt.Sprintf("Now:     %d up to date · %d ready · %d need attention", up, ready, blocked),
		"",
	}
	for _, l := range []string{
		"Each gist lives in its own folder inside the root, with files named <folder>-fa.md and/or <folder>-en.md.",
		"How it works: scan first, report, plan, your confirmation, then execute with a recheck before each item and verification after. Nothing changes before you approve a plan.",
		"Your GitHub sign-in is read from git's credential helper in memory only. No token is stored, logged, or put in a URL.",
		"",
		"Shortcuts",
		"  ↑↓ / mouse   choose        Enter   open / confirm",
		"  1-9          jump          Space   tick in a plan",
		"  r            rescan        d       gist details",
		"  o / y / f    open in browser / copy link / open folder",
		"  Esc          back, changing nothing     q   quit",
		"",
		"About Me",
		"  Erffan_hub",
		"  Telegram: https://t.me/erffan_hub",
		"  X: https://x.com/Erffanhub_00",
		"  GitHub: https://github.com/erffanhub-00",
		"  Gist: https://gist.github.com/erffanhub-00",
	} {
		lines = append(lines, wrapLine(l, inner)...)
	}
	avail := m.height - lipgloss.Height(m.header()) - 3
	if avail < 3 {
		avail = 3
	}
	if len(lines) < avail {
		avail = len(lines) // panel sizes to content, no empty void
	}
	start := min(m.scroll, max(0, len(lines)-avail))
	end := min(len(lines), start+avail)
	b.WriteString(panel("About", accent, lines[start:end], m.width) + "\n")
	b.WriteString(footer(m.width, keyChip("Esc/q", "back")))
	return b.String()
}

func (m Model) resultsView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	inner := m.width - 4
	var lines []string
	for _, r := range m.results {
		icon, color := "✓", green
		if r.Status == "failed" {
			icon, color = "✗", red
		} else if r.Status == "skipped" {
			icon, color = "·", dimC
		}
		for _, l := range wrapLine(r.Name+": "+r.Message, inner-2) {
			lines = append(lines, boldSt(color).Render(icon)+" "+l)
		}
	}
	title := "Results"
	if m.state == stExecuting {
		title = fmt.Sprintf("%s Working… %d item(s) left", m.spinner(), m.remaining)
		if len(lines) == 0 {
			lines = append(lines, dimStyle.Render("Starting…"))
		}
	}
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, inner) {
			lines = append(lines, st(yellow).Render(l))
		}
	}
	avail := m.height - lipgloss.Height(m.header()) - 3
	if avail < 3 {
		avail = 3
	}
	if len(lines) > avail {
		end := len(lines) - min(m.scroll, len(lines)-avail)
		lines = lines[end-avail : end]
	}
	for len(lines) < avail {
		lines = append(lines, "")
	}
	color := green
	if m.state == stExecuting {
		color = accent
	}
	b.WriteString(panel(title, color, lines, m.width) + "\n")
	if m.state == stExecuting {
		b.WriteString(footer(m.width, keyChip("Esc", "stop safely")))
	} else {
		b.WriteString(footer(m.width,
			keyChip("Enter/r", "scan again"), keyChip("q", "quit")))
	}
	return b.String()
}

func (m Model) detailView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	d := m.detail
	inner := m.width - 4
	if d == nil {
		b.WriteString(panel("Gist details", accent,
			[]string{"Loading…"}, m.width) + "\n")
		b.WriteString(footer(m.width, keyChip("Esc", "back")))
		return b.String()
	}
	var info []string
	info = append(info, boldSt(textC).Render(d.Name)+"  "+dimStyle.Render(d.State))
	meta := []string{}
	if d.Branch != "" {
		meta = append(meta, "branch "+d.Branch)
	}
	if d.HeadSHA != "" {
		meta = append(meta, "HEAD "+d.HeadSHA)
	}
	if d.HasCounts {
		meta = append(meta, fmt.Sprintf("ahead %d · behind %d", d.Ahead, d.Behind))
	} else if d.Path != "" && d.Gist != nil {
		meta = append(meta, "no upstream to compare")
	}
	meta = append(meta, d.Visibility)
	if len(meta) > 0 {
		info = append(info, wrapLine(strings.Join(meta, "  ·  "), inner)...)
	}
	if d.RemoteURL != "" {
		info = append(info, dimStyle.Render(truncate(d.RemoteURL, inner)))
	}
	if d.FetchErr != "" {
		for _, l := range wrapLine("⚠ Could not reach GitHub, so ahead/behind may be stale: "+d.FetchErr, inner) {
			info = append(info, st(yellow).Render(l))
		}
	}
	for _, reason := range d.Blocked {
		for _, l := range wrapLine("! "+reason, inner) {
			info = append(info, st(yellow).Render(l))
		}
	}
	if a := m.detailAction(core.ActionCommitPush); a != nil {
		msg := m.commitMsg
		if msg == "" {
			msg = a.CommitMessage
		}
		info = append(info, wrapLine("Commit message: "+msg+"   [e] edit", inner)...)
	}
	// Changed files with checkboxes and +/- counts.
	if len(d.Changes) > 0 {
		info = append(info, "")
		info = append(info, dimStyle.Render("Changed files (Space ticks what a commit includes):"))
		for i, c := range d.Changes {
			box := "[ ]"
			boxColor := dimC
			if m.detailTicked[c.Path] {
				box, boxColor = "[x]", green
			}
			counts := ""
			if c.Binary {
				counts = "binary"
			} else {
				counts = fmt.Sprintf("+%d -%d", c.Added, c.Deleted)
			}
			line := fmt.Sprintf("%s %-28s %-8s %s", box, c.Path, c.Status, counts)
			if i == m.detailIdx && !m.detailFocusDiff {
				info = append(info, lipgloss.NewStyle().Background(selBg).
					Foreground(textC).Bold(true).Width(inner).
					Render(truncate("❯ "+line, inner)))
			} else {
				info = append(info, "  "+boldSt(boxColor).Render(box)+" "+
					truncate(line[len(box)+1:], inner-4))
			}
		}
	} else {
		info = append(info, dimStyle.Render("No local changes."))
	}
	if len(d.Commits) > 0 {
		info = append(info, "")
		info = append(info, dimStyle.Render("Recent commits:"))
		for _, c := range d.Commits {
			info = append(info, truncate(
				fmt.Sprintf("  %s  %s  %s", c.SHA, c.When, c.Subject), inner))
		}
	}
	headerH := lipgloss.Height(m.header())
	foot := footer(m.width,
		keyChip("s", "sync"), keyChip("u", "push"), keyChip("o", "browser"),
		keyChip("y", "copy link"), keyChip("f", "folder"), keyChip("x", "delete"),
		keyChip("Tab", "diff"), keyChip("Esc", "back"))
	avail := m.height - headerH - lipgloss.Height(foot) - 2
	if m.msg != "" {
		avail -= len(wrapLine(m.msg, m.width))
	}
	if avail < 6 {
		avail = 6
	}
	// Split: info panel gets what it needs, diff gets the rest.
	diffH := avail / 2
	if len(d.Changes) == 0 {
		diffH = 3
	}
	infoH := avail - diffH
	if len(info) > infoH {
		// Keep the tail (files/commits) visible.
		info = info[len(info)-infoH:]
	}
	for len(info) < infoH {
		info = append(info, "")
	}
	b.WriteString(panel("Gist details — "+d.Name, accent, info, m.width) + "\n")
	// Diff panel.
	var diffBody []string
	title := "Diff"
	if m.diffFile != "" {
		title = "Diff — " + m.diffFile
		if m.detailFocusDiff {
			title += "  (scrolling; Tab back to files)"
		}
	}
	if len(m.diffLines) == 0 {
		diffBody = []string{dimStyle.Render("Select a changed file to see its diff.")}
	} else {
		start := min(m.diffScroll, max(0, len(m.diffLines)-diffH))
		end := min(len(m.diffLines), start+diffH)
		for _, line := range m.diffLines[start:end] {
			line = truncate(line, inner)
			switch {
			case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
				diffBody = append(diffBody, st(green).Render(line))
			case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
				diffBody = append(diffBody, st(red).Render(line))
			case strings.HasPrefix(line, "@@"):
				diffBody = append(diffBody, st(cyan).Render(line))
			default:
				diffBody = append(diffBody, line)
			}
		}
		if end < len(m.diffLines) && len(diffBody) == diffH && diffH > 0 {
			diffBody[diffH-1] = dimStyle.Render(fmt.Sprintf(
				"… %d more diff lines — wheel or PgDn", len(m.diffLines)-end))
		}
	}
	for len(diffBody) < diffH {
		diffBody = append(diffBody, "")
	}
	b.WriteString(panel(title, cyan, diffBody[:diffH], m.width) + "\n")
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	b.WriteString(foot)
	return b.String()
}

func (m Model) editMessageView() string {
	w := min(m.width, 84)
	inner := w - 4
	lines := wrapLine("Commit message for the ticked changes. Exactly this message will be used; nothing else is committed.", inner)
	lines = append(lines, "")
	input := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).
		Padding(0, 1).Width(inner - 2).Render(m.renderInput(inner - 6))
	lines = append(lines, strings.Split(input, "\n")...)
	box := panel("Edit commit message", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("Enter", "use this message"), keyChip("Ctrl+V", "paste"),
		keyChip("Esc", "keep the shown message"))
}

func (m Model) moveRootView() string {
	w := min(m.width, 84)
	inner := w - 4
	var lines []string
	lines = append(lines, wrapLine(fmt.Sprintf(
		"Your root changed to %s. %d linked gist folder(s) still live in the old root:",
		m.root, len(m.pendingMove)), inner)...)
	lines = append(lines, "")
	for _, path := range m.pendingMove {
		lines = append(lines, "  · "+filepath.Base(path)+"/")
	}
	lines = append(lines, "")
	lines = append(lines, wrapLine(
		"Move them to the new root now? A folder whose name already exists there is skipped, never overwritten. "+
			"Or leave them where they are — the new root is scanned fresh either way, and nothing is deleted.", inner)...)
	box := panel("Move gist folders?", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width,
		keyChip("Enter", "move them"), keyChip("Esc", "leave them, scan new root"))
}

func (m Model) loadingView() string {
	w := min(m.width, 84)
	lines := []string{
		boldSt(accent).Render(m.spinner()) + " " + titleStyle.Render("Loading gist details…"),
		"",
		dimStyle.Render("Checking branch, changes and recent commits. Nothing is changed."),
	}
	box := panel("◆ gist-sync", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("Esc", "back"))
}

func (m Model) newGistView() string {
	w := min(m.width, 84)
	inner := w - 4
	name := strings.TrimSpace(m.newName)
	problem := m.newGistProblem()
	lang := func(on bool, label string) string {
		box := "[ ]"
		if on {
			box = "[x]"
		}
		return box + " " + label
	}
	vis := "secret (only people with the link can see it)"
	if !m.newSecret {
		vis = "public (listed on your GitHub profile)"
	}
	nameShown := m.newName
	if m.newFocus == 0 {
		nameShown = m.renderInput(max(10, inner-20))
	}
	descShown := m.newDesc
	if m.newFocus == 3 {
		descShown = m.renderInput(max(10, inner-20))
	}
	rows := []string{
		"Name:        " + nameShown,
		"Files:       " + lang(m.newFA, "fa (f)") + "   " + lang(m.newEN, "en (e)"),
		"Visibility:  " + vis + "   [Space] switch",
		"Description: " + descShown + "  (English, optional)",
	}
	var lines []string
	lines = append(lines, wrapLine("Start a new gist. The folder and starter file(s) are made in the root for you; nothing goes to GitHub until you confirm.", inner)...)
	lines = append(lines, "")
	for i, row := range rows {
		prefix := "  "
		if i == m.newFocus {
			prefix = "❯ "
		}
		lines = append(lines, wrapLine(prefix+row, inner)...)
	}
	lines = append(lines, "")
	if name != "" {
		files := []string{}
		if m.newFA {
			files = append(files, name+"-fa.md")
		}
		if m.newEN {
			files = append(files, name+"-en.md")
		}
		lines = append(lines, dimStyle.Render(truncate(
			"Will create: "+name+"/  "+strings.Join(files, ", "), inner)))
	}
	if problem != "" {
		lines = append(lines, st(yellow).Render(truncate("⚠ "+problem, inner)))
	} else {
		lines = append(lines, st(green).Render("✓ Ready — Enter on the last field creates the folder."))
	}
	if m.msg != "" {
		lines = append(lines, "")
		for _, l := range wrapLine(m.msg, inner) {
			lines = append(lines, errStyle.Render(l))
		}
	}
	box := panel("Create new gist", magenta, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width,
		keyChip("Tab", "next field"), keyChip("Ctrl+V", "paste"),
		keyChip("Enter", "next / create folder"), keyChip("Esc", "cancel"))
}

func (m Model) newGistDoneView() string {
	w := min(m.width, 84)
	inner := w - 4
	name := strings.TrimSpace(m.newName)
	var lines []string
	lines = append(lines, st(green).Render("✓ Folder created: "+m.newFolder))
	lines = append(lines, "")
	lines = append(lines, wrapLine("Write your gist in the starter file, then publish it. You can also publish now and edit later — syncing pushes your edits.", inner)...)
	lines = append(lines, "")
	lines = append(lines, "  [o] Open the starter file and write")
	lines = append(lines, "  [c] Create the gist on GitHub now")
	lines = append(lines, "  [Enter] Later — just save the folder")
	if m.msg != "" {
		lines = append(lines, "")
		for _, l := range wrapLine(m.msg, inner) {
			lines = append(lines, st(yellow).Render(l))
		}
	}
	_ = name
	box := panel("New gist folder ready", green, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width,
		keyChip("o", "write"), keyChip("c", "publish now"), keyChip("Enter", "later"))
}
