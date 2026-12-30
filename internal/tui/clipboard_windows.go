//go:build windows

package tui

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// Read the Windows clipboard ourselves: with mouse capture on, the
// terminal's own right-click paste never reaches the app, and
// conhost passes Ctrl+V through as a key instead of pasting.
// PowerShell ships with every Windows, so no extra dependency.
func platformClipboard() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-Command",
		"Get-Clipboard -Raw").Output()
	if err != nil {
		return "", errors.New("clipboard unavailable")
	}
	return string(out), nil
}
