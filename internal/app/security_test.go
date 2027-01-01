package app

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestSecurity(t *testing.T) {
	make := func(name string, risks kubernetes.Risk) kubernetes.Pod {
		p := pod("shop", name+"-0", "Running")
		p.Owner, p.Risks = "StatefulSet/"+name, risks
		return p
	}
	m := New(t.Context(), deskCluster{}, Options{Cluster: "test"})
	m = send(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	m = send(m, podsLoaded{at: time.Now(), pods: []kubernetes.Pod{
		make("maybe", kubernetes.MayBeRoot),
		make("many", kubernetes.HostFiles|kubernetes.HostNetwork|kubernetes.Root),
		make("safe", kubernetes.NoMemoryLimit), // that is for the check-up
		make("boss", kubernetes.Privileged),
	}})
	m = run(m, m.goTo(placeOf("Security")))

	expected := []struct {
		name, words string
		health      health
	}{
		{"boss", "full control of its node", warning}, // one big risk goes before three smaller ones
		{"many", "opens the node's files, uses the node's network, runs as root", warning},
		{"maybe", "may run as root", healthy},
	}
	if len(m.desk.rows) != len(expected) {
		t.Fatalf("got %d rows, want %d:\n%s", len(m.desk.rows), len(expected), text(m))
	}
	for i, e := range expected {
		if r := m.desk.rows[i]; r.row.Cells[0] != e.name || r.row.Cells[3] != e.words || r.health != e.health {
			t.Errorf("row %d: got %q with health %d, want %+v", i, r.row.Cells, r.health, e)
		}
	}
	want(t, pressDesk(m, "enter"), "boss-0", "Security        full control of its node")
}
