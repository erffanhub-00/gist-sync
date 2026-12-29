package core

import (
	"os"
	"path/filepath"
	"strings"
)

// parseGitConfig reads .git/config directly, without running git in
// the folder. Identity and dangerous-setting checks must happen
// before any git command runs there. Keys are lowercased
// "section.key" or "section.subsection.key".
func parseGitConfig(path string) map[string]string {
	data, err := os.ReadFile(filepath.Join(path, ".git", "config"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := strings.Index(line, "]")
			if end < 0 {
				continue
			}
			inner := strings.TrimSpace(line[1:end])
			if i := strings.Index(inner, " "); i >= 0 {
				// [remote "origin"] -> remote.origin
				section = strings.ToLower(inner[:i]) + "." +
					strings.Trim(strings.TrimSpace(inner[i+1:]), `"`)
			} else {
				section = strings.ToLower(inner)
			}
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			out[section+"."+strings.ToLower(strings.TrimSpace(line))] = "true"
			continue
		}
		out[section+"."+strings.ToLower(strings.TrimSpace(key))] =
			strings.TrimSpace(value)
	}
	return out
}

// remoteNames lists configured remotes from .git/config.
func remoteNames(path string) []string {
	cfg := parseGitConfig(path)
	seen := map[string]bool{}
	var out []string
	for key := range cfg {
		parts := strings.Split(key, ".")
		if len(parts) == 3 && parts[0] == "remote" && !seen[parts[1]] {
			seen[parts[1]] = true
			out = append(out, parts[1])
		}
	}
	return out
}
