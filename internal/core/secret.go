package core

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	secretNameRe = regexp.MustCompile(
		`(?i)(^\.env(\.|$)|\.pem$|\.key$|^id_rsa|^id_ed25519|\.p12$|^credentials.*\.json$|secret)`)
	secretContentRe = regexp.MustCompile(
		`(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|xox[baprs]-[A-Za-z0-9-]{10,})`)
)

// ScanForSecrets returns suspicious file names, by name or by obvious
// secret content in the first megabyte.
func ScanForSecrets(paths []string) []string {
	var hits []string
	for _, path := range paths {
		name := filepath.Base(path)
		if secretNameRe.MatchString(name) {
			hits = append(hits, name)
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		buf := make([]byte, 1_000_000)
		n, _ := f.Read(buf)
		f.Close()
		if secretContentRe.Match(buf[:n]) {
			hits = append(hits, name)
		}
	}
	return hits
}

// scanTreeForSecrets walks a folder recursively (excluding .git).
func scanTreeForSecrets(root string) []string {
	var files []string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, path)
		}
		return nil
	})
	return ScanForSecrets(files)
}

// scanUnpushed checks file names and diff content of unpushed commits,
// so a secret committed earlier cannot slip out on a push-only run.
func (s *Service) scanUnpushed(ctx context.Context, path string) []string {
	const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	out, err := s.git(ctx, path, 30*time.Second, "diff", "--name-only", "@{u}..HEAD")
	if err != nil {
		out, _ = s.git(ctx, path, 30*time.Second, "diff", "--name-only", emptyTree, "HEAD")
	}
	var hits []string
	for _, name := range strings.Split(out, "\n") {
		name = strings.TrimSpace(name)
		if name != "" && secretNameRe.MatchString(filepath.Base(name)) {
			hits = append(hits, name)
		}
	}
	diff, err := s.git(ctx, path, 30*time.Second, "log", "-p", "@{u}..HEAD")
	if err != nil {
		diff, err = s.git(ctx, path, 30*time.Second, "log", "-p", "HEAD")
	}
	if err == nil {
		if len(diff) > 2_000_000 {
			diff = diff[:2_000_000]
		}
		if secretContentRe.MatchString(diff) {
			hits = append(hits, "unpushed commit content")
		}
	}
	return hits
}

func dedupeSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	// stable, case-insensitive order for display
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && strings.ToLower(out[j]) < strings.ToLower(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
