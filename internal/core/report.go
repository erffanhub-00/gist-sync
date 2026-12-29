package core

import (
	"fmt"
	"strings"
	"unicode"
)

// SanitizeText strips control characters so a hostile file or gist
// name cannot inject terminal escape sequences into output.
func SanitizeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// RenderReport is the plain-text scan report (CLI status/auto/sync).
func RenderReport(scan *Scan) string {
	return SanitizeText(renderReport(scan))
}

func renderReport(scan *Scan) string {
	var b strings.Builder
	b.WriteString("Scan report:\n")
	if !scan.GitHubOK {
		fmt.Fprintf(&b, "  Warning: GitHub could not be checked. %s\n", scan.GitHubErr)
		b.WriteString("  The list below only shows what is on this computer; " +
			"anything that needs GitHub is unknown, NOT confirmed up to date.\n")
	}
	if len(scan.UpToDate) > 0 {
		fmt.Fprintf(&b, "  Up to date (%d): %s\n",
			len(scan.UpToDate), strings.Join(scan.UpToDate, ", "))
	}
	if len(scan.Actions) > 0 {
		fmt.Fprintf(&b, "  Ready (%d):\n", len(scan.Actions))
		for _, a := range scan.Actions {
			fmt.Fprintf(&b, "    %s\n", a.Label())
			for _, line := range a.Detail {
				fmt.Fprintf(&b, "      - %s\n", line)
			}
		}
	}
	if len(scan.Blocked) > 0 {
		fmt.Fprintf(&b, "  Blocked / unknown (%d):\n", len(scan.Blocked))
		for _, item := range scan.Blocked {
			fmt.Fprintf(&b, "    %s:\n", item.Name)
			for _, reason := range item.Reasons {
				fmt.Fprintf(&b, "      - %s\n", reason)
			}
		}
	}
	for _, note := range scan.Notes {
		fmt.Fprintf(&b, "  Note: %s\n", note)
	}
	if len(scan.Actions) == 0 && len(scan.Blocked) == 0 && len(scan.UpToDate) == 0 {
		b.WriteString("  Nothing here yet.\n")
	}
	return b.String()
}

// RenderPlan is the plain-text execution plan.
func RenderPlan(actions []*Action) string {
	var b strings.Builder
	b.WriteString("Plan (nothing has changed yet):\n")
	for i, a := range actions {
		mark := " "
		if a.Selected {
			mark = "x"
		}
		fmt.Fprintf(&b, "  %d. [%s] %s\n", i+1, mark, a.Label())
		for _, line := range a.Detail {
			fmt.Fprintf(&b, "       - %s\n", line)
		}
	}
	return b.String()
}

// FormatGist is one list row: name [FA+EN, public]: files.
func FormatGist(g *Gist) string {
	return SanitizeText(formatGist(g))
}

func formatGist(g *Gist) string {
	s := fmt.Sprintf("%s [%s, %s]", FolderNameForGist(g),
		LanguageLabelForFiles(g.Files), g.Visibility())
	if len(g.Files) > 0 {
		s += ": " + strings.Join(g.Files, ", ")
	}
	return s
}
