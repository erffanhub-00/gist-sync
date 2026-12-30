package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The root folder is chosen once with setup, then remembered. Only the
// folder path is stored, nothing secret. Existing config locations
// from the Python versions are read so the current root carries over:
// %APPDATA%\gist-sync\config.json on Windows,
// ~/.config/gist-sync/config.json elsewhere (and as a legacy fallback
// on Windows too).

func legacyConfigPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "gist-sync", "config.json")
}

// ConfigPath is where settings are saved now.
func ConfigPath() string {
	if runtime.GOOS == "windows" {
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "gist-sync", "config.json")
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "AppData", "Roaming", "gist-sync", "config.json")
	}
	return legacyConfigPath()
}

type fileConfig struct {
	RootDir string `json:"root_dir"`
	BaseDir string `json:"base_dir"`
}

// SavedRoot returns the remembered root, or "" if none/unreadable.
func SavedRoot() string {
	seen := map[string]bool{}
	for _, candidate := range []string{ConfigPath(), legacyConfigPath()} {
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		var c fileConfig
		if json.Unmarshal(data, &c) != nil {
			continue
		}
		if c.RootDir != "" {
			return c.RootDir
		}
		if c.BaseDir != "" {
			return c.BaseDir
		}
	}
	return ""
}

// SaveRoot remembers the chosen root.
func SaveRoot(root string) error {
	target := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("could not save settings to %s: %w", target, err)
	}
	data, _ := json.MarshalIndent(fileConfig{RootDir: root, BaseDir: root}, "", "  ")
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("could not save settings to %s: %w", target, err)
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("could not save settings to %s: %w", target, err)
	}
	return nil
}

// DefaultRoot is ~/gists, offered on first run.
func DefaultRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "gists")
}

// ExpandFolder expands ~ and environment variables to an absolute path.
func ExpandFolder(text string) string {
	text = strings.TrimSpace(text)
	// Windows "Copy as path" wraps the path in double quotes.
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	text = strings.TrimSpace(os.ExpandEnv(text))
	if text == "~" || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, `~\`) {
		home, _ := os.UserHomeDir()
		text = filepath.Join(home, text[1:])
	}
	abs, err := filepath.Abs(text)
	if err != nil {
		return text
	}
	return abs
}

// ValidateRoot ensures root exists as a usable folder (creating it
// if needed) and is writable.
func ValidateRoot(root string) error {
	if err := validateRootShape(root); err != nil {
		return err
	}
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		return fmt.Errorf("that path is a file, not a folder: %s", root)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("could not create folder %s: %w", root, err)
	}
	probe, err := os.CreateTemp(root, ".gist-sync-write-test-*")
	if err != nil {
		return fmt.Errorf("gist-sync cannot write in that folder: %s — pick a folder you own", root)
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name)
	return nil
}
