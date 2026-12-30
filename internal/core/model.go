package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The folder model every gist follows (unchanged standard):
//
//	useful-links/
//	  useful-links-fa.md
//	  useful-links-en.md
//
// One of those files means a single-language gist. Adding the other
// file to the same folder makes the same gist bilingual.

var (
	languages = []string{"fa", "en"}
	folderRe  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

// FileSnap is one file's identity for plan rechecks.
type FileSnap struct {
	Name    string
	Size    int64
	ModNano int64
}

// GistFolder is one direct child folder of the root and its contents.
type GistFolder struct {
	Path      string
	Files     []string // full paths of visible files
	Languages []string
	Errors    []string
}

func (f *GistFolder) Name() string { return filepath.Base(f.Path) }
func (f *GistFolder) Valid() bool  { return len(f.Errors) == 0 }

// LanguageLabel is "FA", "EN", "FA+EN" or "no language file".
func (f *GistFolder) LanguageLabel() string {
	if len(f.Languages) == 0 {
		return "no language file"
	}
	parts := make([]string, len(f.Languages))
	for i, l := range f.Languages {
		parts[i] = strings.ToUpper(l)
	}
	return strings.Join(parts, "+")
}

func expectedFileName(folder, language string) string {
	return folder + "-" + language + ".md"
}

// LanguageOfFile returns "fa"/"en" for a correctly named file, else "".
func LanguageOfFile(folder, file string) string {
	for _, lang := range languages {
		if file == expectedFileName(folder, lang) {
			return lang
		}
	}
	return ""
}

// BaseNameFromFiles returns the shared base name for standard language
// files, or "" for a mixed/non-standard set (never guesses).
func BaseNameFromFiles(names []string) string {
	var clean []string
	for _, n := range names {
		if n != "" {
			clean = append(clean, n)
		}
	}
	if len(clean) == 0 || len(clean) > len(languages) {
		return ""
	}
	bases := map[string]bool{}
	langs := map[string]bool{}
	for _, name := range clean {
		matched := false
		for _, lang := range languages {
			suffix := "-" + lang + ".md"
			if strings.HasSuffix(name, suffix) && len(name) > len(suffix) {
				bases[name[:len(name)-len(suffix)]] = true
				langs[lang] = true
				matched = true
				break
			}
		}
		if !matched {
			return ""
		}
	}
	if len(bases) != 1 || len(langs) != len(clean) {
		return ""
	}
	for base := range bases {
		if folderRe.MatchString(base) {
			return base
		}
	}
	return ""
}

// InspectFolder reports a folder against the standard model. It only
// reports; it never renames, moves or deletes anything.
func InspectFolder(path string) *GistFolder {
	f := &GistFolder{Path: path}
	name := filepath.Base(path)
	if !folderRe.MatchString(name) {
		f.Errors = append(f.Errors,
			"folder name must use lowercase letters, numbers, and hyphens")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		f.Errors = append(f.Errors, fmt.Sprintf("could not read folder: %v", err))
		return f
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	seenLang := map[string]bool{}
	for _, e := range entries {
		en := e.Name()
		if en == ".git" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			f.Errors = append(f.Errors, "symlink is not allowed: "+en)
			continue
		}
		if e.IsDir() {
			if !strings.HasPrefix(en, ".") {
				f.Errors = append(f.Errors, "unexpected subfolder: "+en+"/")
			}
			continue
		}
		if !info.Mode().IsRegular() || strings.HasPrefix(en, ".") {
			continue
		}
		f.Files = append(f.Files, filepath.Join(path, en))
		if lang := LanguageOfFile(name, en); lang != "" {
			seenLang[lang] = true
		} else {
			f.Errors = append(f.Errors, fmt.Sprintf(
				"%s should be named %s or %s", en,
				expectedFileName(name, "fa"), expectedFileName(name, "en")))
		}
	}
	for _, lang := range languages {
		if seenLang[lang] {
			f.Languages = append(f.Languages, lang)
		}
	}
	if len(f.Files) == 0 {
		f.Errors = append(f.Errors, fmt.Sprintf(
			"no language file found; add %s or %s",
			expectedFileName(name, "fa"), expectedFileName(name, "en")))
	}
	return f
}

// ChildFolders lists visible direct child folders of root, sorted.
func ChildFolders(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") ||
			systemFolderNames[strings.ToLower(e.Name())] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		out = append(out, filepath.Join(root, e.Name()))
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(filepath.Base(out[i])) < strings.ToLower(filepath.Base(out[j]))
	})
	return out
}

// LooseRootFiles lists visible files directly in root (they do not
// belong to any gist).
func LooseRootFiles(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") ||
			ignoredFileNames[strings.ToLower(e.Name())] {
			continue
		}
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() {
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// FolderNameForGist: standard language files give the exact shared
// base name; other existing gists fall back to a readable common stem
// so they can be fetched and synced without extra questions.
func FolderNameForGist(g *Gist) string {
	if base := BaseNameFromFiles(g.Files); base != "" {
		return base
	}
	var stems []string
	for _, name := range g.Files {
		if name == "" {
			continue
		}
		stem := name
		if i := strings.LastIndex(name, "."); i > 0 {
			stem = name[:i]
		}
		if stem == "" || stem == "." || stem == ".." ||
			strings.ContainsAny(stem, `/\`) || hasControl(stem) {
			continue
		}
		stems = append(stems, stem)
	}
	if len(stems) == 0 {
		return g.ID
	}
	if len(stems) == 1 {
		return stems[0]
	}
	prefix := commonPrefix(stems)
	prefix = strings.TrimRight(prefix, "-_.")
	if len(prefix) >= 3 {
		return prefix
	}
	return stems[0]
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 32 || (r >= 127 && r <= 159) {
			return true
		}
	}
	return false
}

func commonPrefix(strs []string) string {
	p := strs[0]
	for _, s := range strs[1:] {
		for !strings.HasPrefix(s, p) {
			p = p[:len(p)-1]
			if p == "" {
				return ""
			}
		}
	}
	return p
}

var windowsReserved = func() map[string]bool {
	m := map[string]bool{"con": true, "prn": true, "aux": true, "nul": true}
	for i := 1; i <= 9; i++ {
		m[fmt.Sprintf("com%d", i)] = true
		m[fmt.Sprintf("lpt%d", i)] = true
	}
	return m
}()

var unsafeNameChars = regexp.MustCompile(`[<>:\"/\\|?*\x00-\x1f]`)

// SafeFolderName is a deterministic folder name safe on every
// filesystem. The standard name is kept whenever possible; a taken
// (case-insensitive), hidden, Windows-reserved or unsafe name gets a
// short gist-id suffix. Existing folders are never renamed by this.
func SafeFolderName(g *Gist, taken map[string]bool) string {
	wanted := FolderNameForGist(g)
	cleaned := unsafeNameChars.ReplaceAllString(wanted, "-")
	cleaned = strings.Trim(cleaned, " .-")
	suffix := g.ID
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	base := cleaned
	switch {
	case cleaned == "":
		base = "gist-" + suffix
	case windowsReserved[strings.ToLower(cleaned)]:
		base = cleaned + "-" + suffix
	case cleaned != wanted || taken[strings.ToLower(cleaned)]:
		base = cleaned + "-" + suffix
	default:
		return cleaned
	}
	candidate := base
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s-%d", base, n)
	}
	return candidate
}

// LanguageLabelForFiles labels a gist's files FA/EN/FA+EN/existing.
func LanguageLabelForFiles(files []string) string {
	base := BaseNameFromFiles(files)
	if base == "" {
		return "existing files"
	}
	var parts []string
	for _, lang := range languages {
		for _, f := range files {
			if f == expectedFileName(base, lang) {
				parts = append(parts, strings.ToUpper(lang))
			}
		}
	}
	return strings.Join(parts, "+")
}

// SnapshotFolder captures visible file identities for rechecks.
func SnapshotFolder(folder string) []FileSnap {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var out []FileSnap
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		out = append(out, FileSnap{e.Name(), info.Size(), info.ModTime().UnixNano()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func snapshotsEqual(a, b []FileSnap) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ValidGistName checks a proposed new gist/folder name against the
// naming model. Returns "" when valid, else a plain-language reason.
func ValidGistName(name string) string {
	if name == "" {
		return "type a name, like useful-links"
	}
	if !folderRe.MatchString(name) {
		return "use only lowercase letters, numbers and single hyphens, like useful-links"
	}
	switch strings.ToUpper(name) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "that name is reserved by Windows; pick another"
	}
	return ""
}

// CreateStarterFolder creates root/<name> with starter language
// file(s). It never overwrites: an existing folder (any case) is an
// error. Returns the folder path.
func CreateStarterFolder(root, name string, langs []string) (string, error) {
	if reason := ValidGistName(name); reason != "" {
		return "", fmt.Errorf("%s", reason)
	}
	if len(langs) == 0 {
		return "", fmt.Errorf("choose at least one language file (fa or en)")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("could not read the gists root %s: %v", root, err)
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return "", fmt.Errorf("a folder named %s already exists in the root", e.Name())
		}
	}
	folder := filepath.Join(root, name)
	if err := os.Mkdir(folder, 0o755); err != nil {
		return "", fmt.Errorf("could not create %s: %v", folder, err)
	}
	for _, lang := range langs {
		file := filepath.Join(folder, expectedFileName(name, lang))
		content := "# " + name + "\n"
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			return folder, fmt.Errorf("folder created, but could not write %s: %v", file, err)
		}
	}
	return folder, nil
}
