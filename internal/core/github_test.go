package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/erffanhub-00/gist-sync/internal/gitx"
)

func testGitHub(handler http.HandlerFunc) (*GitHub, *httptest.Server) {
	srv := httptest.NewServer(handler)
	cred := &Credential{Username: []byte("tester"), Password: []byte("secret-token")}
	gh := NewGitHub(cred)
	gh.Base = srv.URL
	return gh, srv
}

func TestListGistsPaginationDedupe(t *testing.T) {
	gh, srv := testGitHub(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("missing auth header")
		}
		page := r.URL.Query().Get("page")
		var batch []map[string]any
		start, count := 0, 100
		if page == "2" {
			start, count = 99, 3 // overlap one id -> dedupe
		}
		for i := start; i < start+count; i++ {
			batch = append(batch, map[string]any{
				"id": fmt.Sprintf("%032x", i), "public": i%2 == 0,
				"html_url": "https://gist.github.com/x",
				"files":    map[string]any{"n-fa.md": map[string]any{"filename": "n-fa.md"}},
			})
		}
		json.NewEncoder(w).Encode(batch)
	})
	defer srv.Close()
	gists, err := gh.ListGists(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(gists) != 102 {
		t.Fatalf("want 102 deduped, got %d", len(gists))
	}
}

func TestCreateAndDeleteGistAPI(t *testing.T) {
	var created map[string]any
	gh, srv := testGitHub(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/gists":
			json.NewDecoder(r.Body).Decode(&created)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{
				"id": idA, "public": false,
				"html_url": "https://gist.github.com/" + idA,
				"files":    map[string]any{"n-fa.md": map[string]any{"filename": "n-fa.md"}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/gists/"+idA:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer srv.Close()
	g, err := gh.CreateGist(context.Background(), "desc", false,
		map[string]string{"n-fa.md": "hello"})
	if err != nil || g.ID != idA || g.Public {
		t.Fatalf("create: %+v %v", g, err)
	}
	files := created["files"].(map[string]any)
	if files["n-fa.md"].(map[string]any)["content"] != "hello" {
		t.Fatalf("payload: %v", created)
	}
	if err := gh.DeleteGist(context.Background(), idA); err != nil {
		t.Fatal(err)
	}
}

func TestAPIErrorMessages(t *testing.T) {
	cases := []struct {
		status  int
		headers map[string]string
		want    string
	}{
		{401, nil, "rejected the saved sign-in"},
		{403, map[string]string{"X-RateLimit-Remaining": "0",
			"X-RateLimit-Reset": fmt.Sprint(time.Now().Unix())}, "rate limit"},
		{500, nil, "HTTP 500"},
	}
	for _, tc := range cases {
		gh, srv := testGitHub(func(w http.ResponseWriter, r *http.Request) {
			for k, v := range tc.headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(tc.status)
			w.Write([]byte(`{"message":"raw secret-token body"}`))
		})
		_, err := gh.Account(context.Background())
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("status %d: err=%v want %q", tc.status, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "secret-token") {
			t.Errorf("error leaks token/body: %v", err)
		}
	}
}

func TestFillCredentialFakeGit(t *testing.T) {
	// Fake git via a shell script; POSIX only.
	script := "#!/bin/sh\ncat >/dev/null\necho username=tester\necho password=tok123\n"
	dir := t.TempDir()
	path := dir + "/fakegit"
	if err := writeExecutable(path, script); err != nil {
		t.Skip("cannot write fake git:", err)
	}
	cred, err := FillCredential(context.Background(), &gitx.Runner{Bin: path})
	if err != nil {
		t.Skip("fake git not runnable here:", err)
	}
	if string(cred.Username) != "tester" || string(cred.Password) != "tok123" {
		t.Fatalf("cred = %q/%q", cred.Username, cred.Password)
	}
	cred.Zero()
	for _, b := range append(cred.Username, cred.Password...) {
		if b != 0 {
			t.Fatal("credential not zeroed")
		}
	}
}
