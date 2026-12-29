// Package gitx runs git (and only git) subprocesses with hard timeouts,
// output-stall detection, controlled cancellation and sanitized errors.
// Raw commands and URLs are never included in returned errors.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Kind classifies how a subprocess ended, so the UI can report timeout,
// network loss, a stalled git, a lingering child and user cancellation
// as different things instead of one vague failure.
type Kind int

const (
	KindOK Kind = iota
	KindGitError
	KindTimeout
	KindStall
	KindNetwork
	KindCancelled
	KindChildWait
	KindNotFound
)

func (k Kind) String() string {
	switch k {
	case KindOK:
		return "ok"
	case KindTimeout:
		return "took too long"
	case KindStall:
		return "git stopped responding"
	case KindNetwork:
		return "network problem"
	case KindCancelled:
		return "cancelled by you"
	case KindChildWait:
		return "a helper process kept running"
	case KindNotFound:
		return "git not found"
	default:
		return "git reported an error"
	}
}

// Error is a sanitized subprocess failure. Msg never contains a raw
// command line, URL or credential.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string {
	if e.Msg == "" {
		return e.Kind.String()
	}
	return e.Kind.String() + ": " + e.Msg
}

// Options controls one subprocess run.
type Options struct {
	Dir     string
	Timeout time.Duration // overall limit; 0 = 60s
	Stall   time.Duration // max silence before declaring a stall; 0 = off
	Stdin   []byte
	Env     []string // extra env, appended to a safe base environment
}

// Runner executes a fixed binary (git). Tests may point it at a fake.
type Runner struct {
	Bin string
	// ExtraEnv is appended to every subprocess environment (tests use
	// it to point git at an isolated global config).
	ExtraEnv []string
}

func New() *Runner { return &Runner{Bin: "git"} }

var (
	urlRe  = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s'"]+`)
	credRe = regexp.MustCompile(`(?i)(password|token|authorization)[=: ]+[^\s]+`)
)

// Sanitize strips URLs and credential-looking fragments from text that
// came from a subprocess, then truncates it for display.
func Sanitize(s string) string {
	s = urlRe.ReplaceAllString(s, "<url>")
	s = credRe.ReplaceAllString(s, "$1=<redacted>")
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

var networkHints = []string{
	"could not resolve host", "connection refused", "connection timed out",
	"network is unreachable", "failed to connect", "rpc failed",
	"early eof", "the remote end hung up", "operation timed out",
	"ssl", "tls", "proxy", "name or service not known",
}

func classify(stderr string) Kind {
	low := strings.ToLower(stderr)
	for _, h := range networkHints {
		if strings.Contains(low, h) {
			return KindNetwork
		}
	}
	return KindGitError
}

type activityWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	last time.Time
}

func (w *activityWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last = time.Now()
	return w.buf.Write(p)
}

func (w *activityWriter) idle() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return time.Since(w.last)
}

func (w *activityWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// Run executes git with args and returns stdout. On failure the error is
// a *Error with a Kind and a sanitized message.
func (r *Runner) Run(ctx context.Context, opts Options, args ...string) (string, error) {
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	full := args
	if len(args) == 0 || args[0] != "credential" {
		// Never execute repo-configured helpers/hooks from scanned
		// folders, and never allow the ext:: transport.
		full = append([]string{
			"--no-pager",
			"-c", "core.hooksPath=" + os.DevNull,
			"-c", "core.fsmonitor=",
			"-c", "protocol.ext.allow=never",
		}, args...)
	}
	cmd := exec.CommandContext(ctx, r.Bin, full...)
	cmd.Dir = opts.Dir
	// Never wait on an invisible terminal prompt. A GUI credential
	// prompt can still appear; the timeout/stall watchdog bounds it.
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=0",
		"LC_ALL=C",
	)
	cmd.Env = append(cmd.Env, r.ExtraEnv...)
	cmd.Env = append(cmd.Env, opts.Env...)
	if opts.Stdin != nil {
		cmd.Stdin = bytes.NewReader(opts.Stdin)
	}
	stdout := &activityWriter{last: time.Now()}
	stderr := &activityWriter{last: time.Now()}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// If git exits but a grandchild keeps the pipes open, do not hang.
	cmd.WaitDelay = 5 * time.Second

	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", &Error{Kind: KindNotFound, Msg: "git is not installed, or Windows cannot find it (not in PATH). Install git, then run gist-sync again"}
		}
		return "", &Error{Kind: KindGitError, Msg: Sanitize(err.Error())}
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var stallErr bool
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err == nil {
				return stdout.String(), nil
			}
			switch {
			case stallErr:
				return stdout.String(), &Error{Kind: KindStall,
					Msg: fmt.Sprintf("git produced no output for %s, so gist-sync stopped it instead of waiting forever", opts.Stall)}
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				return stdout.String(), &Error{Kind: KindTimeout,
					Msg: fmt.Sprintf("this took longer than %s, so gist-sync stopped it instead of waiting forever", timeout)}
			case errors.Is(ctx.Err(), context.Canceled):
				return stdout.String(), &Error{Kind: KindCancelled, Msg: "you stopped it; nothing new was started after that"}
			case errors.Is(err, exec.ErrWaitDelay):
				return stdout.String(), &Error{Kind: KindChildWait,
					Msg: "git finished but a helper process it started kept running, so gist-sync stopped waiting"}
			default:
				msg := Sanitize(lastLines(stderr.String(), 3))
				return stdout.String(), &Error{Kind: classify(stderr.String()), Msg: msg}
			}
		case <-ticker.C:
			if opts.Stall > 0 && stdout.idle() > opts.Stall && stderr.idle() > opts.Stall {
				stallErr = true
				cancel()
			}
		}
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
