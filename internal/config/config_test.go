package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsAreRemembered(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := Load(); got != (Settings{}) {
		t.Errorf("first run: %+v, want nothing", got)
	}
	want := Settings{Layout: "map", Colours: "nord", ReadOnly: true, Quiet: true}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	if got := Load(); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestABrokenFileStaysReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := Save(Settings{}); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{"readonly: true\n  layout: [": true, "layout: [": false} {
		if err := os.WriteFile(filepath.Join(dir, "uhoh", fileName), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Load(); got != (Settings{ReadOnly: want}) {
			t.Errorf("%q: %+v", text, got)
		}
	}
}
