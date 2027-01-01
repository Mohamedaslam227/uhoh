package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Whatever the height, you see where you are and nothing is hidden without a word.
func TestSidebarFits(t *testing.T) {
	names := places()
	for height := 8; height <= 50; height++ {
		m := pressDesk(deskScreen(t, Options{}, 120, height), "left", "home")
		for place, name := range names {
			if m.desk.sidebarCursor != place {
				t.Fatalf("the cursor is at %d, want %d", m.desk.sidebarCursor, place)
			}
			lines := m.sidebar()
			all := ansi.Strip(strings.Join(lines, "\n"))
			if len(lines) > m.bodyRows() {
				t.Fatalf("height %d: %d lines for %d rows", height, len(lines), m.bodyRows())
			}
			if !strings.Contains(all, "▌ "+name) && !strings.Contains(all, "▌   "+name) {
				t.Errorf("height %d: the cursor on %s is not visible:\n%s", height, name, all)
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > sidebarWidth {
					t.Errorf("height %d: too wide: %q", height, ansi.Strip(l))
				}
			}
			for _, g := range sidebarGroups() {
				if !strings.Contains(all, strings.ToUpper(g.title)) && !strings.Contains(all, " more") {
					t.Errorf("height %d at %s: %s is hidden without saying so:\n%s", height, name, g.title, all)
				}
			}
			m = pressDesk(m, "down")
		}
	}
}

func TestSidebarFolds(t *testing.T) {
	// Tall: everything is open.
	m := pressDesk(deskScreen(t, Options{}, 120, 45), "left")
	tall := ansi.Strip(strings.Join(m.sidebar(), "\n"))
	for _, name := range places() {
		if !strings.Contains(tall, name) {
			t.Errorf("%s is missing on a tall screen:\n%s", name, tall)
		}
	}
	if strings.Contains(tall, "▸") {
		t.Errorf("a group is folded on a tall screen:\n%s", tall)
	}

	// Short: a group opens when you reach it, and every heading stays visible.
	m = pressDesk(deskScreen(t, Options{}, 120, 21), "left", "home")
	want(t, m, "Pods", "▸ DATA", "▸ CLUSTER", "▸ ADVICE")
	m = pressDesk(m, "end")
	want(t, m, "ADVICE ─", "Security", "Right-sizing", "▸ WORKLOADS ─", "pgup/pgdn group")
}

func TestSidebarJumpsBetweenGroups(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 120, 20), "left", "home")
	at := func(key, name string) {
		t.Helper()
		m = pressDesk(m, key)
		if got := places()[m.desk.sidebarCursor]; got != name {
			t.Errorf("%s: at %s, want %s", key, got, name)
		}
	}
	at("pgdown", "Pods")
	at("pgdown", "Services")
	at("down", "Ingresses")
	at("pgup", "Services")
	at("pgup", "Pods")
	at("pgup", "Overview")
	at("end", places()[len(places())-1])
	at("pgdown", places()[len(places())-1])
}
