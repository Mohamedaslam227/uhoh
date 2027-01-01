package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestCheckup(t *testing.T) {
	make := func(name, owner, state string, risks kubernetes.Risk) kubernetes.Pod {
		p := pod("shop", name, state)
		p.Owner, p.Risks = owner, risks
		return p
	}
	m := New(t.Context(), deskCluster{}, Options{Cluster: "test"})
	m = send(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	m = send(m, podsLoaded{at: time.Now(), pods: []kubernetes.Pod{
		make("web-a", "Deployment/web", "Running", kubernetes.NoHealthCheck),
		make("web-b", "Deployment/web", "Running", kubernetes.NoHealthCheck),
		make("good-a", "Deployment/good", "Running", 0),
		make("good-b", "Deployment/good", "Running", 0),
		make("agent-a", "DaemonSet/agent", "Running", 0),
		make("db-0", "StatefulSet/db", "Running", kubernetes.NoMemoryLimit|kubernetes.LatestImage),
		make("old-a", "Deployment/old", "Terminating", kubernetes.NoMemoryLimit),
		make("backup-a", "Job/backup", "Completed", kubernetes.NoMemoryLimit),
		make("alone", "", "Running", 0),
	}})
	m = run(m, m.goTo(placeOf("Check-up")))

	var got []string
	for _, r := range m.desk.rows {
		got = append(got, strings.Join(r.row.Cells, "|"))
	}
	expected := []string{
		"db|StatefulSet|1|no memory limit, only one copy, image without a fixed version",
		"alone|Pod|1|only one copy",
		"web|Deployment|2|no health check",
	}
	if strings.Join(got, "\n") != strings.Join(expected, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(expected, "\n"))
	}

	// Enter opens a pod of the workload.
	want(t, pressDesk(m, "enter"), "db-0", "Facts", "Check-up        no memory limit, only one copy, image without a fixed version")
}
