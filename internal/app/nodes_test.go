package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// nodeCluster has nodes with trouble, and no metrics-server.
type nodeCluster struct{ deskCluster }

func (nodeCluster) Usage(context.Context) (kubernetes.Usage, error) {
	return kubernetes.Usage{Nodes: []kubernetes.NodeUsage{
		{Name: "n1", Ready: true}, {Name: "n2", Ready: true, Trouble: []string{"low on disk", "memory 95% full"}},
		{Name: "n3"}, {Name: "n4", Trouble: []string{"low on memory"}}, {Name: "n5", Ready: true, Trouble: []string{"memory 92% full"}},
	}}, errors.New("no metrics")
}

func TestNodesWithTrouble(t *testing.T) {
	m := send(New(t.Context(), nodeCluster{}, Options{}), tea.WindowSizeMsg{Width: 140, Height: 40})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	m = send(m, m.loadUsage()())
	want(t, m, "CPU and memory are not available", "3 of 5 ready   ✗ n2 low on disk and memory 95% full, n3 not ready and 1 more   ▲ n5 memory 92% full")

	if line := deskScreen(t, Options{}, 140, 40).nodeSummary(); strings.ContainsAny(line, "✗▲") {
		t.Errorf("a healthy node has a warning: %q", line)
	}
}

func TestPressureHealth(t *testing.T) {
	columns := []kubernetes.Column{{Name: "Name"}, {Name: "Status"}, {Name: kubernetes.PressureColumn}}
	for value, expected := range map[string]health{"none": healthy, "?": healthy, "low on disk": broken, "low on disk, memory 95% full": broken, "memory 92% full": warning} {
		if got := rowHealth(columns, kubernetes.Row{Cells: []string{"n", "Ready", value}}); got != expected {
			t.Errorf("%q: health %d, want %d", value, got, expected)
		}
	}
}
