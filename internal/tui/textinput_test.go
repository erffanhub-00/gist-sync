package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func rootModel() Model {
	m := New(nil, "/tmp/gists", true, "3.0.2", nil)
	m.width, m.height = 100, 40
	return m
}

func sendKey(t *testing.T, m Model, msg tea.KeyMsg) Model {
	t.Helper()
	updated, _ := m.key(msg)
	return updated.(Model)
}

func TestDefaultPrefilledSelectedEnterReady(t *testing.T) {
	m := rootModel()
	if m.input != "/tmp/gists" || !m.inputSelected {
		t.Fatalf("prefill = %q selected=%v", m.input, m.inputSelected)
	}
	if len(m.suggestions) == 0 || m.suggestions[0].path != "/tmp/gists" {
		t.Fatalf("suggestions = %+v", m.suggestions)
	}
	// Typing replaces the selected default instead of appending.
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'E'}})
	if m.input != "E" {
		t.Fatalf("typing must replace selected default, got %q", m.input)
	}
}

func TestTabCyclesSuggestions(t *testing.T) {
	m := rootModel()
	if len(m.suggestions) < 2 {
		t.Skip("only one suggestion in this environment")
	}
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != m.suggestions[1].path || !m.inputSelected {
		t.Fatalf("tab input = %q want %q", m.input, m.suggestions[1].path)
	}
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.input != m.suggestions[0].path {
		t.Fatalf("shift+tab input = %q", m.input)
	}
}

func TestBracketedPasteQuotedPath(t *testing.T) {
	m := rootModel()
	m = sendKey(t, m, tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(`"E:\my gists" `),
		Paste: true,
	})
	if m.input != `E:\my gists` {
		t.Fatalf("pasted input = %q", m.input)
	}
}

func TestCtrlVPasteFromClipboard(t *testing.T) {
	old := readClipboard
	readClipboard = func() (string, error) { return `"D:\gists"` + "\r\n", nil }
	defer func() { readClipboard = old }()
	m := rootModel()
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.input != `D:\gists` {
		t.Fatalf("ctrl+v input = %q", m.input)
	}
	// Shift+Insert and right-click paste the same way.
	readClipboard = func() (string, error) { return `F:\other`, nil }
	m.setInput("", false)
	updated, _ := m.mouse(tea.MouseMsg{Button: tea.MouseButtonRight,
		Action: tea.MouseActionPress, X: 5, Y: 5})
	m = updated.(Model)
	if m.input != `F:\other` {
		t.Fatalf("right-click paste input = %q", m.input)
	}
	// Empty clipboard: clear message, input untouched.
	readClipboard = func() (string, error) { return "", errors.New("empty") }
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.input != `F:\other` || !strings.Contains(m.msg, "clipboard") {
		t.Fatalf("empty paste: input=%q msg=%q", m.input, m.msg)
	}
}

func TestCtrlCombosNeverCorrupt(t *testing.T) {
	m := rootModel()
	m.setInput(`E:\gists`, false)
	for _, kt := range []tea.KeyType{
		tea.KeyCtrlB, tea.KeyCtrlD, tea.KeyCtrlF, tea.KeyCtrlG,
		tea.KeyCtrlL, tea.KeyCtrlN, tea.KeyCtrlP, tea.KeyCtrlQ,
		tea.KeyCtrlR, tea.KeyCtrlS, tea.KeyCtrlT, tea.KeyCtrlX,
		tea.KeyCtrlY, tea.KeyCtrlZ, tea.KeyF1, tea.KeyF5,
	} {
		m = sendKey(t, m, tea.KeyMsg{Type: kt})
		if m.input != `E:\gists` {
			t.Fatalf("key %v corrupted input: %q", kt, m.input)
		}
	}
	// Unmapped Windows keys arrive as KeyRunes with a NUL rune.
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{0}})
	if m.input != `E:\gists` {
		t.Fatalf("NUL rune inserted: %q", m.input)
	}
	// Alt+letter must not insert either.
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	if m.input != `E:\gists` {
		t.Fatalf("alt+x inserted: %q", m.input)
	}
}

func TestCursorEditing(t *testing.T) {
	m := rootModel()
	m.setInput(`E:\gists`, false)
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyLeft})
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'X'}})
	if m.input != `E:\gistXs` {
		t.Fatalf("insert at cursor = %q", m.input)
	}
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyHome})
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyDelete})
	if m.input != `:\gistXs` {
		t.Fatalf("delete at home = %q", m.input)
	}
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlE})
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlW})
	if m.input != `:\` {
		t.Fatalf("ctrl+w = %q", m.input)
	}
	m.setInput(`E:\gists`, false)
	m = sendKey(t, m, tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.input != "" {
		t.Fatalf("ctrl+u = %q", m.input)
	}
}

func TestLongInputScrollsAndFits(t *testing.T) {
	m := rootModel()
	m.setInput(`E:\`+strings.Repeat("very-long-folder-name\\", 12)+"gists", false)
	checkFits(t, m, "root long path")
	shown := m.renderInput(20)
	if len([]rune(shown)) > 21 {
		t.Fatalf("rendered input too wide: %q", shown)
	}
	if !strings.Contains(shown, "▌") {
		t.Fatalf("cursor not visible: %q", shown)
	}
}

func TestCleanPathInput(t *testing.T) {
	cases := map[string]string{
		`"E:\gists"`:        `E:\gists`,
		`  E:\gists  `:      `E:\gists`,
		"E:\\gists\r\njunk": `E:\gists`,
		`'E:\gists'`:        `E:\gists`,
		"":                  "",
	}
	for in, want := range cases {
		if got := cleanPathInput(in); got != want {
			t.Errorf("cleanPathInput(%q) = %q want %q", in, got, want)
		}
	}
}
