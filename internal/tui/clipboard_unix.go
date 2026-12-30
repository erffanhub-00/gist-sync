//go:build !windows

package tui

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"
)

// Bracketed paste normally covers Unix terminals; this is the
// fallback for Ctrl+V / Shift+Insert / right-click.
func platformClipboard() (string, error) {
	var cmds [][]string
	if runtime.GOOS == "darwin" {
		cmds = [][]string{{"pbpaste"}}
	} else {
		cmds = [][]string{
			{"wl-paste", "--no-newline"},
			{"xclip", "-selection", "clipboard", "-o"},
			{"xsel", "--clipboard", "--output"},
		}
	}
	for _, c := range cmds {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		out, err := exec.CommandContext(ctx, path, c[1:]...).Output()
		cancel()
		if err == nil {
			return string(out), nil
		}
	}
	return "", errors.New("clipboard unavailable")
}

func platformClipboardWrite(text string) error {
	var cmds [][]string
	if runtime.GOOS == "darwin" {
		cmds = [][]string{{"pbcopy"}}
	} else {
		cmds = [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
	}
	for _, c := range cmds {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		cmd := exec.CommandContext(ctx, path, c[1:]...)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			continue
		}
		if err := cmd.Start(); err != nil {
			cancel()
			continue
		}
		stdin.Write([]byte(text))
		stdin.Close()
		err = cmd.Wait()
		cancel()
		if err == nil {
			return nil
		}
	}
	return errors.New("clipboard unavailable")
}

func platformOpen(target string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", target).Start()
	}
	return exec.Command("xdg-open", target).Start()
}
