// Package history remembers what you changed with uhoh, in a file on this computer.
// It never holds what was in an object before or after, because that can be a secret.
package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Entry is one change.
type Entry struct {
	Time      time.Time `json:"time"`
	Cluster   string    `json:"cluster"`
	Namespace string    `json:"namespace,omitempty"`
	What      string    `json:"what"`    // such as "Restart deployment/web"
	Command   string    `json:"command"` // the same in kubectl
	Failed    bool      `json:"failed,omitempty"`
}

// File keeps one entry on each line.
type File struct{ path string }

// Open finds the file. It is made when there is something to write.
func Open() (File, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return File{}, fmt.Errorf("find the home folder: %w", err)
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return File{filepath.Join(dir, "uhoh", "history.jsonl")}, nil
}

// Where is the path of the file.
func (f File) Where() string { return f.path }

// Add writes one entry at the end. Two open uhohs don't disturb each other, because
// each entry is one write.
func (f File) Add(e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // only this user can read it
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	return errors.Join(err, file.Close())
}

// Load returns the entries, newest first. Lines that are broken are skipped.
func (f File) Load() ([]Entry, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Entry
	for line := range bytes.Lines(data) {
		var e Entry
		if json.Unmarshal(line, &e) == nil && e.What != "" {
			all = append(all, e)
		}
	}
	slices.Reverse(all)
	return all, nil
}
