package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestRoomOnNodes(t *testing.T) {
	const gibi = 1 << 30
	on := func(node, name string, cpu, memory int64) kubernetes.Pod {
		p := pod("shop", name, "Running")
		p.Node, p.Promised = node, kubernetes.Amount{CPU: cpu, Memory: memory}
		return p
	}
	ended := on("n1", "backup", 0, 0)
	ended.Done = true
	table := kubernetes.Table{Columns: []kubernetes.Column{{Name: "Name"}, {Name: kubernetes.PressureColumn}, {Name: "Age"}}}
	for _, n := range []string{"n1", "n2", "n3"} {
		table.Rows = append(table.Rows, kubernetes.Row{Name: n, Cells: []string{n, "none", "1d"}})
	}
	rows := func(opts Options) string {
		m := send(New(t.Context(), deskCluster{}, opts), tea.WindowSizeMsg{Width: 140, Height: 30})
		m = send(m, podsLoaded{at: time.Now(), pods: []kubernetes.Pod{on("n1", "a", 1500, gibi), on("n1", "b", 500, gibi), ended, on("n2", "c", 9000, 0), on("", "waiting", 100, 0)}})
		m.desk.nodes = []kubernetes.NodeUsage{
			{Name: "n1", Used: kubernetes.Amount{CPU: 400, Memory: gibi}, Capacity: kubernetes.Amount{CPU: 4000, Memory: 4 * gibi}, MaxPods: 110},
			{Name: "n2", Capacity: kubernetes.Amount{CPU: 4000, Memory: 4 * gibi}, MaxPods: 110}, // no metrics, and too much promised
		}
		var lines []string
		for _, r := range m.withRoom(table).Rows {
			lines = append(lines, strings.Join(r.Cells, "|"))
		}
		return strings.Join(lines, "\n")
	}
	if got, want := rows(Options{}), `n1|none|10%|25%|2.0|2.0 Gi|2|1d|2.0 of 4.0 cores and 2.0 Gi of 4.0 Gi memory are not promised to a pod yet. It has 2 of at most 110 pods.
n2|none|?|?|0.0|4.0 Gi|1|1d|0.0 of 4.0 cores and 4.0 Gi of 4.0 Gi memory are not promised to a pod yet. It has 1 of at most 110 pods.
n3|none|?|?|?|?|?|1d|`; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// With one namespace we don't see the other pods, so free room would be a guess.
	if got := rows(Options{Namespace: "shop"}); !strings.HasPrefix(got, "n1|none|10%|25%|?|?|?|1d|\n") {
		t.Errorf("with -n, got:\n%s", got)
	}
	if got := len(table.Rows[0].Cells); got != 3 {
		t.Errorf("the table that came in has changed: %d cells", got)
	}
}
