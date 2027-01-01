package app

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// cronCluster has one CronJob for each way a run can end.
type cronCluster struct {
	deskCluster
	asked *int
}

func (c cronCluster) List(ctx context.Context, r kubernetes.Resource, namespace string) (kubernetes.Table, error) {
	if r.Name != kubernetes.CronJobs.Name {
		return c.deskCluster.List(ctx, r, namespace)
	}
	*c.asked++
	t := kubernetes.Table{Columns: []kubernetes.Column{{Name: "Name"}, {Name: kubernetes.LastRunColumn}}}
	for _, s := range [][2]string{{"backup", "failed"}, {"again", "failed, runs again"}, {"cleanup", "late 3h"}, {"gone", "no success"}, {"busy", "running"}, {"off", "paused"}, {"report", "fine"}} {
		t.Rows = append(t.Rows, kubernetes.Row{Namespace: "shop", Name: s[0], Cells: s[:]})
	}
	return t, nil
}

func TestCronJobs(t *testing.T) {
	asked := 0
	m := send(New(t.Context(), cronCluster{asked: &asked}, Options{}), tea.WindowSizeMsg{Width: 140, Height: 40})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	m = send(m, m.loadUsage()())
	m = send(m, m.loadUsage()())
	want(t, m, "  CronJobs  ✗ not fine: shop/backup (failed), shop/again (failed, runs again) and 1 more")
	if asked != 1 {
		t.Errorf("asked %d times within a minute, want 1", asked)
	}

	m = run(m, m.goTo(placeOf("CronJobs")))
	want(t, m, "LAST RUN", "late 3h")
	expected := map[string]health{"backup": broken, "again": broken, "cleanup": broken, "gone": warning, "busy": changing, "off": healthy, "report": healthy}
	if len(m.desk.rows) != len(expected) {
		t.Errorf("got %d rows, want %d", len(m.desk.rows), len(expected))
	}
	for _, r := range m.desk.rows {
		if h := expected[r.row.Name]; r.health != h {
			t.Errorf("%s: health %d, want %d", r.row.Name, r.health, h)
		}
	}
}
