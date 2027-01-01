// Package config remembers settings between runs. It never holds passwords.
package config

import (
	"bytes"
	"os"
	"path/filepath"

	"sigs.k8s.io/yaml"
)

// Settings are what uhoh remembers.
type Settings struct {
	Layout  string `json:"layout,omitempty"`
	Colours string `json:"colours,omitempty"`
	Quiet   bool   `json:"quiet,omitempty"` // no sound when something starts to fail

	// ReadOnly is only written by you, never by uhoh.
	ReadOnly bool `json:"readonly,omitempty"`
}

// folder is ~/.config/uhoh, on Linux and Mac.
func folder() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "uhoh"), nil
}

const fileName = "config.yaml"

// ThemeFolder is where your own themes go, or "" if there is no home folder.
func ThemeFolder() string {
	dir, err := folder()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "themes")
}

// Load returns the last settings. Without them, or with a broken file, everything is
// standard, because a colour is no reason to refuse to start.
func Load() Settings {
	var s Settings
	dir, err := folder()
	if err != nil {
		return s
	}
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		return Settings{}
	}
	if yaml.Unmarshal(data, &s) != nil {
		// A mistake in the file must not switch off the protection that is in it.
		return Settings{ReadOnly: bytes.Contains(data, []byte("readonly"))}
	}
	return s
}

// Save remembers the settings for the next run.
func Save(s Settings) error {
	dir, err := folder()
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, fileName), data, 0o600)
}
