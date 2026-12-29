package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

// Credential is the stored GitHub sign-in, held in memory only and
// zeroed as soon as the API work is done. It is never logged, saved,
// put in an argument or a URL.
type Credential struct {
	Username []byte
	Password []byte
}

func (c *Credential) Zero() {
	for i := range c.Username {
		c.Username[i] = 0
	}
	for i := range c.Password {
		c.Password[i] = 0
	}
}

// FillCredential asks git's credential helper (Git Credential Manager
// on Windows) for the stored github.com HTTPS credential, over pipes.
func FillCredential(ctx context.Context, git *gitx.Runner) (*Credential, error) {
	out, err := git.Run(ctx, gitx.Options{
		Timeout: 30 * time.Second,
		Stdin:   []byte("protocol=https\nhost=github.com\n\n"),
	}, "credential", "fill")
	if err != nil {
		return nil, fmt.Errorf("no saved GitHub sign-in was found on this computer. " +
			"Sign in once with git (for example by cloning a private repository), " +
			"so Git Credential Manager stores it, then try again")
	}
	cred := &Credential{}
	for _, line := range strings.Split(out, "\n") {
		k, v, found := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !found {
			continue
		}
		switch k {
		case "username":
			cred.Username = []byte(v)
		case "password":
			cred.Password = []byte(v)
		}
	}
	if len(cred.Password) == 0 {
		cred.Zero()
		return nil, fmt.Errorf("the saved GitHub sign-in is incomplete. Sign in again with git, then try again")
	}
	return cred, nil
}

// GitHub is a minimal API client for gists.
type GitHub struct {
	Base  string // https://api.github.com
	HTTP  *http.Client
	Token []byte // borrowed from Credential; not owned, never saved
}

func NewGitHub(cred *Credential) *GitHub {
	return &GitHub{
		Base:  "https://api.github.com",
		HTTP:  &http.Client{Timeout: 30 * time.Second},
		Token: cred.Password,
	}
}

func (g *GitHub) do(ctx context.Context, method, path string, payload any, wantStatus int, v any) error {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+string(g.Token))
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub could not be reached — this looks like a network problem. Check your internet connection, then try again")
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("GitHub rejected the saved sign-in (it may have expired). Sign in again with git, then try again")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			if ts, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
				return fmt.Errorf("GitHub asked gist-sync to slow down (rate limit). Nothing is wrong with your account; try again after %s",
					time.Unix(ts, 0).Format("15:04"))
			}
			return fmt.Errorf("GitHub asked gist-sync to slow down (rate limit). Nothing is wrong with your account; wait a few minutes, then try again")
		}
		return fmt.Errorf("GitHub refused the request (HTTP %d). Your sign-in may not have permission for gists; check it on GitHub, then try again", resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound && method != http.MethodGet:
		return fmt.Errorf("GitHub could not find that gist (it may already be deleted)")
	case resp.StatusCode != wantStatus:
		return fmt.Errorf("GitHub returned an error (HTTP %d). This is usually temporary; wait a moment, then try again", resp.StatusCode)
	}
	if v != nil {
		if err := json.Unmarshal(data, v); err != nil {
			return fmt.Errorf("GitHub sent a response gist-sync could not read. Nothing was changed; try again, and if it keeps happening, check githubstatus.com")
		}
	}
	return nil
}

// Account returns the login the credential belongs to.
func (g *GitHub) Account(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := g.do(ctx, http.MethodGet, "/user", nil, http.StatusOK, &user); err != nil {
		return "", err
	}
	if user.Login == "" {
		return "", fmt.Errorf("GitHub did not say which account this sign-in belongs to, so gist-sync stopped rather than guess. Sign in again with git, then try again")
	}
	return user.Login, nil
}

type apiGist struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Public      bool   `json:"public"`
	HTMLURL     string `json:"html_url"`
	Truncated   bool   `json:"truncated"`
	Files       map[string]struct {
		Filename string `json:"filename"`
	} `json:"files"`
}

func (a *apiGist) toGist() *Gist {
	g := &Gist{ID: a.ID, Description: a.Description, Public: a.Public, HTMLURL: a.HTMLURL, Truncated: a.Truncated}
	for name := range a.Files {
		g.Files = append(g.Files, name)
	}
	sort.Strings(g.Files)
	return g
}

// ListGists returns every gist of the account, public and secret,
// following pagination and deduping by id.
func (g *GitHub) ListGists(ctx context.Context) ([]*Gist, error) {
	var out []*Gist
	seen := map[string]bool{}
	for page := 1; ; page++ {
		var batch []apiGist
		path := fmt.Sprintf("/gists?per_page=100&page=%d", page)
		if err := g.do(ctx, http.MethodGet, path, nil, http.StatusOK, &batch); err != nil {
			return nil, err
		}
		for i := range batch {
			if batch[i].ID == "" || seen[batch[i].ID] {
				continue
			}
			seen[batch[i].ID] = true
			out = append(out, batch[i].toGist())
		}
		if len(batch) < 100 {
			return out, nil
		}
	}
}

// CreateGist creates a gist from file contents and returns it.
func (g *GitHub) CreateGist(ctx context.Context, description string, public bool, files map[string]string) (*Gist, error) {
	type fileBody struct {
		Content string `json:"content"`
	}
	payload := struct {
		Description string              `json:"description"`
		Public      bool                `json:"public"`
		Files       map[string]fileBody `json:"files"`
	}{Description: description, Public: public, Files: map[string]fileBody{}}
	for name, content := range files {
		payload.Files[name] = fileBody{Content: content}
	}
	var created apiGist
	if err := g.do(ctx, http.MethodPost, "/gists", payload, http.StatusCreated, &created); err != nil {
		return nil, err
	}
	if created.ID == "" {
		return nil, fmt.Errorf("GitHub did not return a gist id")
	}
	return created.toGist(), nil
}

// DeleteGist deletes one gist by id.
func (g *GitHub) DeleteGist(ctx context.Context, id string) error {
	return g.do(ctx, http.MethodDelete, "/gists/"+id, nil, http.StatusNoContent, nil)
}
