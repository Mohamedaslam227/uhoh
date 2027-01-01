package app

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// serviceCluster has one Service for each kind of answer.
type serviceCluster struct{ deskCluster }

func (c serviceCluster) List(ctx context.Context, r kubernetes.Resource, namespace string) (kubernetes.Table, error) {
	if r.Name != kubernetes.Services.Name {
		return c.deskCluster.List(ctx, r, namespace)
	}
	t := kubernetes.Table{Columns: []kubernetes.Column{{Name: "Name"}, {Name: kubernetes.PodsReadyColumn}}}
	for _, s := range [][2]string{{"down-a", "0/2"}, {"down-b", "0/1"}, {"down-c", "0/1"}, {"off", "no pods"}, {"half", "1/2"}, {"fine", "2/2"}, {"outside", "-"}, {"unknown", "?"}} {
		t.Rows = append(t.Rows, kubernetes.Row{Namespace: "shop", Name: s[0], Cells: s[:]})
	}
	return t, nil
}

func TestServicesNobodyAnswers(t *testing.T) {
	m := send(New(t.Context(), serviceCluster{}, Options{}), tea.WindowSizeMsg{Width: 120, Height: 40})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	m = send(m, m.loadUsage()())
	want(t, m, "  Services  ✗ no ready pods: shop/down-a, shop/down-b and 1 more")

	m = run(m, m.goTo(placeOf("Services")))
	want(t, m, "PODS READY", "no pods")
	expected := map[string]health{"down-a": broken, "off": warning, "half": warning, "fine": healthy, "outside": healthy, "unknown": healthy}
	for _, r := range m.desk.rows {
		if h, ok := expected[r.row.Name]; ok && r.health != h {
			t.Errorf("%s: health %d, want %d", r.row.Name, r.health, h)
		}
	}
}
