// Package lockfile implements Git's "<file>.lock" protocol: a writer
// creates the lock exclusively, writes the new content into it, and
// renames it over the target to commit atomically.
package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Lock is a held lock on a file.
type Lock struct {
	path string
	f    *os.File
	done bool
}

// Acquire takes the lock for path, creating parent directories as needed.
func Acquire(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("unable to create '%s.lock': file exists; another git process "+
				"seems to be running in this repository; if it crashed, remove the file manually", path)
		}
		return nil, fmt.Errorf("unable to create '%s.lock': %v", path, err)
	}
	return &Lock{path: path, f: f}, nil
}

// Write appends data to the lock file.
func (l *Lock) Write(p []byte) (int, error) { return l.f.Write(p) }

// Commit renames the lock file over the target.
func (l *Lock) Commit() error {
	if l.done {
		return errors.New("lock already released")
	}
	l.done = true
	if err := l.f.Close(); err != nil {
		os.Remove(l.path + ".lock")
		return err
	}
	if err := os.Rename(l.path+".lock", l.path); err != nil {
		os.Remove(l.path + ".lock")
		return err
	}
	return nil
}

// Rollback discards the lock without touching the target. It is safe to
// call after Commit.
func (l *Lock) Rollback() {
	if l.done {
		return
	}
	l.done = true
	l.f.Close()
	os.Remove(l.path + ".lock")
}
