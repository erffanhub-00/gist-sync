package tui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Single-line text entry shared by the root picker, the commit
// message editor and the create-form description.
//
// Windows terminals deliver paste three different ways, and all of
// them must work: bracketed paste (KeyMsg.Paste), Ctrl+V passed
// through as a key (conhost / terminals without a paste binding),
// and Shift+Insert / right-click, which the app must service from
// the clipboard itself because mouse capture blocks the terminal's
// own right-click paste. Ctrl+letter combos and function keys must
// never insert control characters: on Windows an unmapped key such
// as Insert arrives as KeyRunes with a NUL rune, which used to
// corrupt the field.

// readClipboard is swapped out in tests.
var readClipboard = platformClipboard

// cleanInsertedText keeps printable runes only. Newlines and tabs
// from a paste become nothing (single-line field), control and
// escape characters are dropped, never inserted.
func cleanInsertedText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			// dropped: single-line field
		case unicode.IsPrint(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cleanPathInput normalizes a typed/pasted folder path: first line
// only, surrounding whitespace trimmed, and one pair of surrounding
// quotes removed (Windows "Copy as path" wraps the path in quotes).
func cleanPathInput(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(cleanInsertedText(s))
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') {
			s = strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

// setInput replaces the shared input field. selected=true renders
// the whole value highlighted and makes the first typed/pasted
// character replace it (the prefilled default path behavior).
func (m *Model) setInput(value string, selected bool) {
	m.input = value
	m.cursor = len([]rune(value))
	m.inputSelected = selected && value != ""
}

// insertText inserts cleaned text at the cursor, replacing the
// whole value first when it is selected.
func (m *Model) insertText(text string) {
	text = cleanInsertedText(text)
	if text == "" {
		return
	}
	if m.inputSelected {
		m.input = ""
		m.cursor = 0
		m.inputSelected = false
	}
	r := []rune(m.input)
	cur := min(max(m.cursor, 0), len(r))
	ins := []rune(text)
	r = append(r[:cur], append(ins, r[cur:]...)...)
	m.input = string(r)
	m.cursor = cur + len(ins)
}

// pasteFromClipboard services Ctrl+V / Shift+Insert / right-click.
func (m *Model) pasteFromClipboard(pathField bool) {
	text, err := readClipboard()
	if err != nil || strings.TrimSpace(text) == "" {
		m.msg = "Nothing could be pasted from the clipboard. Copy a path first, then press Ctrl+V."
		return
	}
	if pathField {
		text = cleanPathInput(text)
	}
	m.msg = ""
	m.insertText(text)
}

// handleTextKey processes one key for the shared input field.
// It returns false for keys the caller still owns (enter, esc, tab
// in some screens). pathField enables path cleaning on paste.
func (m *Model) handleTextKey(msg tea.KeyMsg, pathField bool) bool {
	// Bracketed paste: the whole pasted text in one message.
	if msg.Paste {
		text := string(msg.Runes)
		if pathField {
			text = cleanPathInput(text)
		}
		m.msg = ""
		m.insertText(text)
		return true
	}
	r := []rune(m.input)
	cur := min(max(m.cursor, 0), len(r))
	switch msg.String() {
	case "ctrl+v", "shift+insert":
		m.pasteFromClipboard(pathField)
	case "backspace":
		if m.inputSelected {
			m.input, m.cursor, m.inputSelected = "", 0, false
		} else if cur > 0 {
			m.input = string(append(r[:cur-1], r[cur:]...))
			m.cursor = cur - 1
		}
	case "delete":
		if m.inputSelected {
			m.input, m.cursor, m.inputSelected = "", 0, false
		} else if cur < len(r) {
			m.input = string(append(r[:cur], r[cur+1:]...))
			m.cursor = cur
		}
	case "left":
		m.inputSelected = false
		m.cursor = max(0, cur-1)
	case "right":
		m.inputSelected = false
		m.cursor = min(len(r), cur+1)
	case "ctrl+left", "alt+left":
		m.inputSelected = false
		m.cursor = wordLeft(r, cur)
	case "ctrl+right", "alt+right":
		m.inputSelected = false
		m.cursor = wordRight(r, cur)
	case "home", "ctrl+a":
		m.inputSelected = false
		m.cursor = 0
	case "end", "ctrl+e":
		m.inputSelected = false
		m.cursor = len(r)
	case "ctrl+u":
		// Delete everything before the cursor (whole line when the
		// value is selected or the cursor is at the end).
		if m.inputSelected {
			m.input, m.cursor, m.inputSelected = "", 0, false
		} else {
			m.input = string(r[cur:])
			m.cursor = 0
		}
	case "ctrl+k":
		if m.inputSelected {
			m.input, m.cursor, m.inputSelected = "", 0, false
		} else {
			m.input = string(r[:cur])
			m.cursor = cur
		}
	case "ctrl+w":
		if m.inputSelected {
			m.input, m.cursor, m.inputSelected = "", 0, false
		} else {
			start := wordLeft(r, cur)
			m.input = string(append(r[:start], r[cur:]...))
			m.cursor = start
		}
	default:
		// Only genuine printable runes are inserted. Ctrl/Alt
		// combos, function keys and NUL runes from unmapped
		// Windows keys are ignored, never inserted.
		if msg.Type == tea.KeyRunes && !msg.Alt {
			m.msg = ""
			m.insertText(string(msg.Runes))
			return true
		}
		if msg.Type == tea.KeySpace {
			m.msg = ""
			m.insertText(" ")
			return true
		}
		return false
	}
	return true
}

func wordLeft(r []rune, cur int) int {
	i := cur
	for i > 0 && (r[i-1] == ' ' || r[i-1] == '\\' || r[i-1] == '/') {
		i--
	}
	for i > 0 && r[i-1] != ' ' && r[i-1] != '\\' && r[i-1] != '/' {
		i--
	}
	return i
}

func wordRight(r []rune, cur int) int {
	i := cur
	for i < len(r) && r[i] != ' ' && r[i] != '\\' && r[i] != '/' {
		i++
	}
	for i < len(r) && (r[i] == ' ' || r[i] == '\\' || r[i] == '/') {
		i++
	}
	return i
}

// renderInput renders the field value inside width columns with a
// visible cursor, horizontal scrolling for long values, and the
// whole value highlighted while it is selected.
func (m Model) renderInput(width int) string {
	if width < 4 {
		width = 4
	}
	r := []rune(m.input)
	cur := min(max(m.cursor, 0), len(r))
	if m.inputSelected && len(r) > 0 {
		shown := r
		if len(shown) > width {
			shown = shown[:width]
		}
		return lipgloss.NewStyle().Background(selBg).Foreground(textC).
			Render(string(shown))
	}
	// Scroll so the cursor (plus its block) stays visible.
	start := 0
	if cur >= width {
		start = cur - width + 1
	}
	end := min(len(r), start+width)
	visible := r[start:end]
	pos := cur - start
	var b strings.Builder
	if start > 0 && len(visible) > 0 {
		b.WriteString("…")
		visible = visible[1:]
		pos--
		if pos < 0 {
			pos = 0
		}
	}
	b.WriteString(string(visible[:pos]))
	b.WriteString("▌")
	b.WriteString(string(visible[pos:]))
	return b.String()
}
