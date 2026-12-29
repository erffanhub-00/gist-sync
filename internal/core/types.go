// Package core is gist-sync's engine: scan, plan, confirm, recheck,
// execute, verify. Nothing changes during a scan. Actions run only
// after the user confirms a plan, each one is rechecked against the
// approved state right before it runs, and the result is verified
// before success is reported.
package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

// Gist is one gist on GitHub.
type Gist struct {
	ID          string
	Description string
	Files       []string
	Public      bool
	HTMLURL     string
	Truncated   bool
}

// Visibility is "public" or "secret" for display.
func (g *Gist) Visibility() string {
	if g.Public {
		return "public"
	}
	return "secret"
}

// ActionKind is one executable step in a plan.
type ActionKind string

const (
	ActionClone      ActionKind = "clone"
	ActionPull       ActionKind = "pull"
	ActionPush       ActionKind = "push"
	ActionCommitPush ActionKind = "commit-push"
	ActionCreate     ActionKind = "create"
	ActionRelink     ActionKind = "relink"
	ActionRestore    ActionKind = "restore"
)

// Action is one approved-plan step with the state it was approved in.
type Action struct {
	Kind       ActionKind
	Name       string
	Detail     []string
	Path       string // local folder (empty for clone until executed)
	TargetName string // folder name for clone/restore
	Gist       *Gist

	ExpectedHead     string
	ExpectedUpstream string
	ExpectedDirty    []string // sorted porcelain lines
	Snapshot         []FileSnap

	Selected bool

	// CommitMessage is shown in the plan and editable before
	// confirming; CommitFiles limits a commit-push to ticked files
	// (nil = every change shown in the plan).
	CommitMessage string
	CommitFiles   []string

	// Create choices, filled by the UI/CLI prompt before execution.
	CreateAsked  bool
	CreateSecret bool
	CreateDesc   string
}

// Label is the one-line plan description.
func (a *Action) Label() string {
	verbs := map[ActionKind]string{
		ActionClone:      "clone from GitHub",
		ActionPull:       "pull updates from GitHub",
		ActionPush:       "push commits to GitHub",
		ActionCommitPush: "commit local changes and push",
		ActionCreate:     "create a new gist on GitHub",
		ActionRelink:     "relink this folder to its gist on GitHub",
		ActionRestore:    "restore the folder left aside by an interrupted create",
	}
	v, ok := verbs[a.Kind]
	if !ok {
		v = string(a.Kind)
	}
	return a.Name + ": " + v
}

// Blocked is a folder/gist gist-sync will not touch, with reasons.
type Blocked struct {
	Name    string
	Reasons []string
}

// Scan is the full classification of a root.
type Scan struct {
	Root      string
	Account   string
	GitHubOK  bool
	GitHubErr string
	Gists     []*Gist
	Actions   []*Action
	Blocked   []Blocked
	UpToDate  []string
	Notes     []string
}

// SelectedActions returns the actions still toggled on.
func (s *Scan) SelectedActions() []*Action {
	var out []*Action
	for _, a := range s.Actions {
		if a.Selected {
			out = append(out, a)
		}
	}
	return out
}

// Result is the outcome of one executed (or skipped) action.
type Result struct {
	Name    string
	Kind    ActionKind
	Status  string // ok | skipped | failed
	Message string
}

// API is the GitHub API surface gist-sync needs.
type API interface {
	Account(ctx context.Context) (string, error)
	ListGists(ctx context.Context) ([]*Gist, error)
	CreateGist(ctx context.Context, description string, public bool, files map[string]string) (*Gist, error)
	DeleteGist(ctx context.Context, id string) error
}

// Service wires git, the GitHub list source and the API factory.
// Tests inject fakes; production uses credential fill + the real API.
type Service struct {
	Git *gitx.Runner
	// Source returns account + gists for a scan.
	Source func(ctx context.Context) (string, []*Gist, error)
	// APISource returns an API client plus a cleanup that zeroes the
	// credential. Called only when a create/delete actually runs.
	APISource func(ctx context.Context) (API, func(), error)
	// CloneURL builds the https clone URL for a gist id.
	CloneURL func(id string) string
	// ExePath, when inside a gist folder, blocks that folder.
	ExePath string
}

// ProductionService is the real credential + API wiring.
func ProductionService(git *gitx.Runner) *Service {
	s := &Service{Git: git}
	s.CloneURL = func(id string) string {
		return "https://gist.github.com/" + id + ".git"
	}
	s.Source = func(ctx context.Context) (string, []*Gist, error) {
		cred, err := FillCredential(ctx, git)
		if err != nil {
			return "", nil, err
		}
		defer cred.Zero()
		api := NewGitHub(cred)
		account, err := api.Account(ctx)
		if err != nil {
			return "", nil, err
		}
		gists, err := api.ListGists(ctx)
		if err != nil {
			return "", nil, err
		}
		return account, gists, nil
	}
	s.APISource = func(ctx context.Context) (API, func(), error) {
		cred, err := FillCredential(ctx, git)
		if err != nil {
			return nil, nil, err
		}
		return NewGitHub(cred), cred.Zero, nil
	}
	return s
}

func (s *Service) cloneURL(id string) string {
	if s.CloneURL != nil {
		return s.CloneURL(id)
	}
	return "https://gist.github.com/" + id + ".git"
}

// DescribeDirty turns porcelain lines into plain language.
func DescribeDirty(lines []string) []string {
	var out []string
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		code, name := line[:2], strings.Trim(line[3:], `"`)
		switch {
		case code == "??":
			out = append(out, "new file: "+name)
		case strings.Contains(code, "D"):
			out = append(out, "deleted: "+name)
		case strings.Contains(code, "R"):
			out = append(out, "renamed: "+name)
		default:
			out = append(out, "changed: "+name)
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
