package app

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// rolloutCluster has one Deployment for each kind of rollout.
type rolloutCluster struct{ deskCluster }

func (c rolloutCluster) List(ctx context.Context, r kubernetes.Resource, namespace string) (kubernetes.Table, error) {
	if r.Name != kubernetes.Deployments.Name {
		return c.deskCluster.List(ctx, r, namespace)
	}
	t := kubernetes.Table{Columns: []kubernetes.Column{{Name: "Name"}, {Name: "Ready"}, {Name: kubernetes.RolloutColumn}, {Name: "Problem", Wide: true}}}
	for _, d := range [][4]string{{"worker", "2/3", "stuck at 1/3", "timed out progressing"}, {"old-pods-work", "3/3", "stuck at 1/3", "timed out"},
		{"busy", "3/3", "updating 1/3", ""}, {"waiting", "3/3", "paused at 1/3", ""}, {"half", "1/2", "done", ""}, {"fine", "3/3", "done", ""}, {"off", "0/0", "-", ""}, {"unknown", "1/1", "?", ""}} {
		t.Rows = append(t.Rows, kubernetes.Row{Namespace: "shop", Name: d[0], Cells: d[:]})
	}
	return t, nil
}

func TestStuckRollouts(t *testing.T) {
	m := send(New(t.Context(), rolloutCluster{}, Options{}), tea.WindowSizeMsg{Width: 140, Height: 40})
	pods := shop()
	for i := range pods {
		if pods[i].Name == "worker" {
			pods[i].Owner = "Deployment/worker"
		}
	}
	m = send(m, podsLoaded{pods: pods, at: time.Now()})
	m = send(m, m.loadUsage()())
	want(t, m, "  Rollouts  ✗ stuck: shop/worker (keeps crashing and restarting), shop/old-pods-work")

	m = run(m, m.goTo(placeOf("Deployments")))
	expected := map[string]health{"worker": broken, "old-pods-work": broken, "busy": changing, "waiting": changing,
		"half": warning, "fine": healthy, "off": healthy, "unknown": healthy}
	if len(m.desk.rows) != len(expected) {
		t.Errorf("got %d rows, want %d", len(m.desk.rows), len(expected))
	}
	for _, r := range m.desk.rows {
		if h := expected[r.row.Name]; r.health != h {
			t.Errorf("%s: health %d, want %d", r.row.Name, r.health, h)
		}
	}
	want(t, m, "ROLLOUT", "stuck at 1/3")
	want(t, pressDesk(m, "enter"), "Problem", "timed out progressing") // the list has no room for it
}
