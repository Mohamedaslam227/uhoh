package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/history"
)

type fakeHistory struct {
	entries *[]history.Entry
	full    *bool
}

func (h fakeHistory) Add(e history.Entry) error {
	if *h.full {
		return errors.New("disk full")
	}
	*h.entries = append([]history.Entry{e}, *h.entries...)
	return nil
}
func (h fakeHistory) Load() ([]history.Entry, error) { return *h.entries, nil }
func (fakeHistory) Where() string                    { return "/tmp/history" }

func TestHistoryRemembersChanges(t *testing.T) {
	m, _, fail := changeScreen(t, 2)
	h := fakeHistory{&[]history.Entry{}, new(bool)}
	m.opts.History = h
	scale := func() {
		t.Helper()
		before := len(*h.entries)
		m = pressAll(typeText(pressAll(m, "a"), "scale"), "enter", "5", "enter")
		if len(*h.entries) != before {
			t.Fatal("it is in the history before y")
		}
		m = pressAll(m, "y")
	}
	scale()
	e := (*h.entries)[0]
	if e.Cluster != "test" || e.Namespace != "shop" || !strings.Contains(e.What, "Scale to 5") || e.Command != "kubectl scale deployment/deployments-a -n shop --replicas=5 --context test" || e.Failed {
		t.Errorf("entry: %+v", e)
	}
	*fail = errors.New("the password hunter2 is not allowed")
	scale()
	if e := (*h.entries)[0]; !e.Failed || strings.Contains(fmt.Sprintf("%+v", e), "hunter2") {
		t.Errorf("a failed one: %+v", e)
	}
	*fail = nil
	m = pressAll(m, "esc")

	m = pressAll(typeText(pressAll(m, ":"), "history"), "enter")
	want(t, m, "What you did with uhoh", "✓", "✗", "failed", "Scale to 5", "in shop", "$ kubectl scale", "/tmp/history")
	m = pressAll(m, "esc")
	if m.paper != nil {
		t.Error("esc did not close it")
	}

	*h.full = true
	scale()
	want(t, m, "done: Scale to 5", "the history was not written: disk full")
}

func TestHistoryAlwaysFits(t *testing.T) {
	for _, size := range [][2]int{{40, 8}, {100, 24}, {200, 50}} {
		m := deskScreen(t, Options{Cluster: "prod"}, size[0], size[1])
		m = send(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		var all []history.Entry
		for i := range 100 {
			all = append(all, history.Entry{Time: time.Now().Add(-time.Duration(i) * 5 * time.Hour), Cluster: "gke_project_zone_" + strings.Repeat("long", 9), What: strings.Repeat("Restart ", 20) + fmt.Sprint(i), Command: strings.Repeat("kubectl ", 40)})
		}
		m.opts.History = fakeHistory{&all, new(bool)}
		m = run(m, m.openHistory())
		for _, key := range []string{"down", "pgdown", "end", "down", "home", "up"} {
			m = pressDesk(m, key)
			lines := strings.Split(ansi.Strip(m.draw()), "\n")
			if len(lines) != size[1] {
				t.Fatalf("%v after %s: %d lines", size, key, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] {
					t.Fatalf("%v after %s: too wide: %q", size, key, line)
				}
			}
		}
	}
	m := deskScreen(t, Options{}, 100, 24)
	m.opts.History = fakeHistory{&[]history.Entry{}, new(bool)}
	want(t, run(m, m.openHistory()), "Nothing yet")
}
