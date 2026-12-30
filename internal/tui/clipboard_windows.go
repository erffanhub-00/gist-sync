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

func platformClipboardWrite(text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "clip.exe")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if _, err := stdin.Write([]byte(text)); err != nil {
		return err
	}
	stdin.Close()
	return cmd.Wait()
}

func platformOpen(target string) error {
	// start is a cmd builtin; empty title argument first so a
	// quoted path is never taken as the window title.
	return exec.Command("cmd.exe", "/c", "start", "", target).Start()
}
