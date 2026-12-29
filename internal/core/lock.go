package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// One gist-sync run per root at a time. A lock left by a dead or very
// old run is taken over with a notice; a live holder blocks clearly.

const (
	LockName       = ".gist-sync.lock"
	lockStaleAfter = 2 * time.Hour
	TmpPrefix      = ".gist-sync-tmp-"
	RelinkPrefix   = ".gist-sync-relink-"
	MarkerName     = ".gist-sync-marker"
)

// AcquireLock takes the per-root lock. The returned release removes it.
func AcquireLock(root string) (release func(), notice string, err error) {
	path := filepath.Join(root, LockName)
	for attempt := 0; attempt < 2; attempt++ {
		f, ferr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if ferr == nil {
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), time.Now().Format("2006-01-02 15:04"))
			f.Close()
			return func() { os.Remove(path) }, notice, nil
		}
		if !os.IsExist(ferr) {
			return nil, "", fmt.Errorf("could not create the lock file: %w", ferr)
		}
		if lockHolderAlive(path) {
			return nil, "", fmt.Errorf(
				"another gist-sync run is already working on this root (%s). "+
					"Wait for it to finish; if no run is active, delete that lock file and retry", path)
		}
		notice = "Removed a stale gist-sync lock from an old run."
		os.Remove(path)
	}
	return nil, "", fmt.Errorf("could not take the lock for this root (%s)", path)
}

func lockHolderAlive(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		return false
	}
	if pid == os.Getpid() {
		return true
	}
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > lockStaleAfter {
		return false
	}
	return processAlive(pid)
}
