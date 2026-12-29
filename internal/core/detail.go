package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

// FileChange is one changed file with line counts.
type FileChange struct {
	Path    string
	Status  string // new | changed | deleted | renamed
	Added   int
	Deleted int
	Binary  bool
}

// CommitInfo is one recent commit.
type CommitInfo struct {
	SHA     string
	Subject string
	When    string
}

// GistDetail is everything the per-gist page shows.
type GistDetail struct {
	Name       string
	Path       string // "" when missing locally
	Gist       *Gist
	Branch     string
	HeadSHA    string
	Upstream   string
	Ahead      int
	Behind     int
	HasCounts  bool
	RemoteURL  string
	Visibility string
	State      string // plain-language state from the scan
	Blocked    []string
	Changes    []FileChange
	Commits    []CommitInfo
	FetchErr   string
}

// Detail gathers the per-gist page data. Fetch only; nothing changes.
func (s *Service) Detail(ctx context.Context, root, name string, scan *Scan) *GistDetail {
	d := &GistDetail{Name: name, Visibility: "unknown"}
	path := filepath.Join(root, name)
	if isDir(path) {
		d.Path = path
	}
	if scan != nil {
		for _, a := range scan.Actions {
			if a.Name == name {
				d.State = a.Label()
				if a.Gist != nil && a.Gist.ID != "" {
					d.Gist = a.Gist
				}
			}
		}
		for _, b := range scan.Blocked {
			if b.Name == name {
				d.Blocked = b.Reasons
				d.State = "blocked — gist-sync will not touch this"
			}
		}
		for _, n := range scan.UpToDate {
			if n == name {
				d.State = "up to date"
			}
		}
	}
	if d.Path == "" {
		if d.State == "" {
			d.State = "missing locally"
		}
		if d.Gist != nil {
			d.Visibility = d.Gist.Visibility()
			d.RemoteURL = "https://gist.github.com/" + d.Gist.ID + ".git"
		}
		return d
	}
	if !isGitFolder(d.Path) {
		inspected := InspectFolder(d.Path)
		if inspected.Valid() {
			d.State = fmt.Sprintf("new %s gist folder, not created yet", inspected.LanguageLabel())
		} else if d.State == "" {
			d.State = "invalid gist folder"
			d.Blocked = inspected.Errors
		}
		for _, f := range inspected.Files {
			d.Changes = append(d.Changes, FileChange{
				Path: filepath.Base(f), Status: "new",
				Added: countLines(f),
			})
		}
		return d
	}

	// Linked clone.
	id := s.GistRemoteID(ctx, d.Path)
	if scan != nil {
		for _, g := range scan.Gists {
			if g.ID == id {
				d.Gist = g
			}
		}
	}
	if d.Gist != nil {
		d.Visibility = d.Gist.Visibility()
	} else if id != "" {
		d.Gist = &Gist{ID: id}
	}
	d.RemoteURL = stripUserinfo(s.originURL(ctx, d.Path))
	if out, err := s.git(ctx, d.Path, gitTimeout,
		"symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		d.Branch = strings.TrimSpace(out)
	} else {
		d.Branch = "(detached HEAD)"
	}
	d.HeadSHA = shortSHA(s.headSHA(ctx, d.Path))
	if id != "" {
		if _, err := s.Git.Run(ctx, gitx.Options{
			Dir: d.Path, Timeout: fetchTimeout, Stall: fetchStall,
		}, "fetch", "--progress", "origin"); err != nil {
			d.FetchErr = err.Error()
		}
	}
	d.Upstream = shortSHA(s.upstreamSHA(ctx, d.Path))
	if d.Upstream != "" {
		if out, err := s.git(ctx, d.Path, gitTimeout,
			"rev-list", "--left-right", "--count", "HEAD...@{u}"); err == nil {
			fields := strings.Fields(out)
			if len(fields) == 2 {
				d.Ahead, _ = strconv.Atoi(fields[0])
				d.Behind, _ = strconv.Atoi(fields[1])
				d.HasCounts = true
			}
		}
	}
	d.Changes = s.fileChanges(ctx, d.Path)
	if out, err := s.git(ctx, d.Path, gitTimeout,
		"log", "-10", "--format=%h%x09%ad%x09%s", "--date=short"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) == 3 {
				d.Commits = append(d.Commits, CommitInfo{parts[0], parts[2], parts[1]})
			}
		}
	}
	if d.State == "" {
		d.State = "up to date"
	}
	return d
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func stripUserinfo(url string) string {
	if i := strings.Index(url, "://"); i >= 0 {
		rest := url[i+3:]
		if j := strings.Index(rest, "@"); j >= 0 {
			return url[:i+3] + rest[j+1:]
		}
	}
	return url
}

func countLines(path string) int {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return 0
	}
	n := strings.Count(string(data), "\n")
	if !strings.HasSuffix(string(data), "\n") {
		n++
	}
	return n
}

// fileChanges merges porcelain status with diff --numstat counts.
func (s *Service) fileChanges(ctx context.Context, path string) []FileChange {
	dirty, err := dirtyLines(ctx, s, path)
	if err != nil {
		return nil
	}
	counts := map[string][2]int{}
	binary := map[string]bool{}
	if out, err := s.git(ctx, path, gitTimeout, "diff", "HEAD", "--numstat"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) != 3 {
				continue
			}
			name := parts[2]
			if i := strings.Index(name, " => "); i >= 0 {
				name = name[i+4:]
				name = strings.Trim(name, "{}")
			}
			if parts[0] == "-" {
				binary[name] = true
				continue
			}
			added, _ := strconv.Atoi(parts[0])
			deleted, _ := strconv.Atoi(parts[1])
			counts[name] = [2]int{added, deleted}
		}
	}
	var changes []FileChange
	for _, line := range dirty {
		if len(line) < 4 {
			continue
		}
		code, name := line[:2], strings.Trim(line[3:], `"`)
		status := "changed"
		switch {
		case code == "??":
			status = "new"
		case strings.Contains(code, "D"):
			status = "deleted"
		case strings.Contains(code, "R"):
			status = "renamed"
			if i := strings.Index(name, " -> "); i >= 0 {
				name = name[i+4:]
			}
		}
		c := FileChange{Path: name, Status: status, Binary: binary[name]}
		if n, ok := counts[name]; ok {
			c.Added, c.Deleted = n[0], n[1]
		} else if status == "new" {
			c.Added = countLines(filepath.Join(path, name))
		}
		changes = append(changes, c)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes
}

// Diff returns the unified diff for one changed file, capped.
func (s *Service) Diff(ctx context.Context, path, file string) string {
	const cap = 200_000
	out, err := s.git(ctx, path, gitTimeout, "diff", "HEAD", "--", file)
	if err == nil && strings.TrimSpace(out) != "" {
		if len(out) > cap {
			return out[:cap] + "\n… diff truncated (very large change)\n"
		}
		return out
	}
	// Untracked file: show it as all-added.
	data, rerr := os.ReadFile(filepath.Join(path, file))
	if rerr != nil {
		return fmt.Sprintf("(no diff available for %s)", file)
	}
	if len(data) > cap {
		data = data[:cap]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "new file: %s\n", file)
	for _, line := range strings.Split(string(data), "\n") {
		b.WriteString("+" + line + "\n")
	}
	if len(data) == cap {
		b.WriteString("… diff truncated (very large file)\n")
	}
	return b.String()
}
