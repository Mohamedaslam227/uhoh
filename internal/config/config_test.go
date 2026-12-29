package config

import "testing"

func TestSettingsAreRemembered(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := Load(); got != (Settings{}) {
		t.Errorf("first run: %+v, want nothing", got)
	}
	want := Settings{Layout: "map", Colours: "nord"}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	if got := Load(); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
