package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// CheckRoot describes a candidate root without creating anything:
// what exists there and what gist-sync would do. Used for the live
// preview in the folder picker.
func CheckRoot(root string) (status string, err error) {
	if err := validateRootShape(root); err != nil {
		return "", err
	}
	info, statErr := os.Stat(root)
	switch {
	case statErr == nil && !info.IsDir():
		return "", fmt.Errorf("that path is a file, not a folder: %s", root)
	case statErr == nil:
		children := ChildFolders(root)
		linked := 0
		for _, c := range children {
			if isGitFolder(c) {
				linked++
			}
		}
		if len(root) > 180 {
			return "This folder exists, but the path is very long; Windows programs may struggle. A shorter root path works better.", nil
		}
		if len(children) == 0 {
			return "This folder exists and is empty. Your gists will be cloned into it, one folder per gist.", nil
		}
		return fmt.Sprintf("This folder exists with %d folder(s) inside, %d linked to gists. It will be scanned as-is; nothing is moved or deleted.",
			len(children), linked), nil
	case os.IsNotExist(statErr):
		parent := filepath.Dir(root)
		if _, err := os.Stat(parent); err != nil {
			if runtime.GOOS == "windows" && len(root) >= 2 && root[1] == ':' {
				if _, verr := os.Stat(root[:3]); verr != nil {
					return "", fmt.Errorf("drive %s is not available (missing or unmounted). Plug it in or pick a folder on another drive", root[:2])
				}
			}
			return "This folder does not exist yet and neither does its parent. gist-sync will create the folders, then clone your gists into it.", nil
		}
		return "This folder does not exist yet. gist-sync will create it, then clone your gists into it, one folder per gist.", nil
	default:
		return "", fmt.Errorf("that folder cannot be read: %s (%v)", root, statErr)
	}
}

// validateRootShape refuses system/home/gist-internal roots.
func validateRootShape(root string) error {
	lower := strings.ToLower(root)
	home, _ := os.UserHomeDir()
	if home != "" && strings.EqualFold(filepath.Clean(root), filepath.Clean(home)) {
		return fmt.Errorf("that is your home folder; gist folders would mix with everything else. Pick a dedicated folder such as %s", filepath.Join(home, "gists"))
	}
	if runtime.GOOS == "windows" {
		if len(root) <= 3 {
			return fmt.Errorf("that is the root of a drive; pick the gists folder itself instead")
		}
		for _, bad := range []string{`\windows`, `\program files`, `\program files (x86)`, `\programdata`} {
			if strings.Contains(lower, bad) {
				return fmt.Errorf("that is a Windows system folder, so gist-sync will not use it: %s", root)
			}
		}
	} else {
		if lower == "/" {
			return fmt.Errorf("that is the filesystem root; pick the gists folder itself instead")
		}
		for _, bad := range []string{"/usr", "/etc", "/bin", "/sbin", "/var", "/system"} {
			if lower == bad || strings.HasPrefix(lower, bad+"/") {
				return fmt.Errorf("that is a system folder, so gist-sync will not use it: %s", root)
			}
		}
	}
	// Inside a gist folder (or any git repo) is never a root.
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git", "config")); err == nil {
			return fmt.Errorf("that folder is inside a git repository (%s), so gist folders would nest inside it. Pick a folder outside any repository", dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	return nil
}

// DetectRootCandidate suggests a root from the current folder, like
// git does: the folder itself when it already holds gist folders, or
// its parent when run inside one gist folder. It only suggests; the
// user always sees and confirms it.
func DetectRootCandidate(cwd string) string {
	hasGistChild := func(dir string) bool {
		for _, child := range ChildFolders(dir) {
			if isGitFolder(child) &&
				gistRemoteRe.MatchString(parseGitConfig(child)["remote.origin.url"]) {
				return true
			}
		}
		return false
	}
	if hasGistChild(cwd) {
		return cwd
	}
	if isGitFolder(cwd) &&
		gistRemoteRe.MatchString(parseGitConfig(cwd)["remote.origin.url"]) {
		if parent := filepath.Dir(cwd); hasGistChild(parent) {
			return parent
		}
	}
	return ""
}

// LinkedFolders lists root child folders linked to a gist.
func LinkedFolders(ctx context.Context, s *Service, root string) []string {
	var out []string
	for _, path := range ChildFolders(root) {
		if isGitFolder(path) && s.GistRemoteID(ctx, path) != "" {
			out = append(out, path)
		}
	}
	return out
}

// MoveLinkedFolders moves linked gist folders from old root to new
// root. Only called after explicit confirmation. A folder whose name
// already exists in the new root is skipped, never overwritten.
func MoveLinkedFolders(ctx context.Context, s *Service, oldRoot, newRoot string) (moved, skipped []string, err error) {
	for _, path := range LinkedFolders(ctx, s, oldRoot) {
		target := filepath.Join(newRoot, filepath.Base(path))
		if _, err := os.Lstat(target); err == nil {
			skipped = append(skipped, filepath.Base(path)+
				" (already exists in the new root; left where it is)")
			continue
		}
		if err := moveTree(path, target); err != nil {
			return moved, skipped, fmt.Errorf("could not move %s: %w", filepath.Base(path), err)
		}
		moved = append(moved, filepath.Base(path))
	}
	return moved, skipped, nil
}

// moveTree renames, falling back to copy+remove across volumes. The
// source is removed only after the copy verifies.
func moveTree(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		os.RemoveAll(dst)
		return err
	}
	if _, err := os.Stat(filepath.Join(dst, ".git", "config")); err != nil {
		os.RemoveAll(dst)
		return fmt.Errorf("copy did not verify, original kept")
	}
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

var systemFolderNames = map[string]bool{
	"$recycle.bin": true, "system volume information": true,
	"recycler": true, "recovery": true, "$winreagent": true,
	"config.msi": true, "msocache": true,
}

var ignoredFileNames = map[string]bool{
	"desktop.ini": true, "thumbs.db": true, ".ds_store": true,
	"icon\r": true,
}
