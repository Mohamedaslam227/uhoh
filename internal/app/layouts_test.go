package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/theme"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// Every layout, also yours, must be complete and fit the screen.
func TestLayouts(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range layouts() {
		if seen[l.name] {
			t.Errorf("two layouts are called %q", l.name)
		}
		seen[l.name] = true
		if l.draw == nil || l.key == nil || l.keys == nil || l.command == nil || l.moveTo == nil || l.chosen == nil {
			t.Fatalf("layout %q is not complete", l.name)
		}
		for _, size := range [][2]int{{80, 20}, {120, 30}, {200, 50}} {
			m := New(t.Context(), deskCluster{}, Options{Cluster: "test", Layout: l.name})
			m = send(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) > size[1] {
				t.Errorf("%s at %v: %d lines", l.name, size, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] {
					t.Errorf("%s at %v: a line is %d wide", l.name, size, ansi.StringWidth(line))
				}
			}
		}
	}
}

func TestChooseColours(t *testing.T) {
	themes, err := theme.All("")
	if err != nil {
		t.Fatal(err)
	}
	var saved string
	m := New(t.Context(), deskCluster{}, Options{Themes: themes, Save: func(_, colours string, _ bool) error { saved = colours; return nil }})
	m = send(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	m = pressDesk(m, "T")
	if !m.picker.open {
		t.Fatal("T must open the list of colours")
	}
	for _, r := range "nord" {
		m = pressDesk(m, string(r))
	}
	if m = pressDesk(m, "enter"); m.colours != "nord" || saved != "nord" {
		t.Errorf("colours %q, saved %q, want nord", m.colours, saved)
	}
}

func placeOf(title string) int { return slices.Index(places(), title) }

// Every pod view, also yours, needs a cell for each column.
func TestPodViews(t *testing.T) {
	for _, v := range podViews() {
		if v.group == "" {
			t.Errorf("%s needs a group in the sidebar", v.title)
		}
		m := New(t.Context(), deskCluster{}, Options{Cluster: "test"})
		m = send(m, tea.WindowSizeMsg{Width: 160, Height: 30})
		db := pod("data", "db-0", "Running")
		db.Kind = "postgres"
		m = send(m, podsLoaded{pods: []kubernetes.Pod{db}, at: time.Now()})
		m = run(m, m.goTo(placeOf(v.title)))
		m = run(m, m.restartUsage())
		want(t, m, v.title, v.command, "all keys")
		for _, r := range v.rows(m) {
			if len(r.row.Cells) != len(v.columns) {
				t.Errorf("%s: %d cells for %d columns", v.title, len(r.row.Cells), len(v.columns))
			}
		}
	}
}
