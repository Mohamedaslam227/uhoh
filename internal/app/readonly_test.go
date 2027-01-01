package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestReadOnlyOffersNoChange(t *testing.T) {
	done, fail := []string{}, error(nil)
	c := changeCluster{done: &done, fail: &fail}
	m := send(New(t.Context(), c, Options{Cluster: "test", ReadOnly: true}), tea.WindowSizeMsg{Width: 120, Height: 30})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	want(t, m, "read-only", "● ")

	// A Deployment has only actions that change it.
	deployments := pressAll(run(m, m.goToForTest(2)), "a")
	if deployments.picker.open {
		t.Errorf("actions are offered:\n%s", text(deployments))
	}
	want(t, deployments, "read-only, so there is nothing to do here with Deployments")

	// A pod still has its logs and ports, but no shell, which could change anything.
	pods := pressAll(run(m, m.goToForTest(podsPlace)), "a")
	want(t, pods, "Logs", "Forward a port")
	for _, word := range []string{"shell", "Delete"} {
		if strings.Contains(text(pods), word) {
			t.Errorf("%q is offered:\n%s", word, text(pods))
		}
	}

	// Even when asked directly, and in the next cluster too.
	next, _ := m.enterCluster(clusterOpened{m.session, "other", c, nil})
	for _, m := range []Model{m, next.(Model)} {
		if err := m.source.Apply(t.Context(), kubernetes.Change{Title: "x"}, kubernetes.Preview{}); !errors.Is(err, errReadOnly) || len(done) > 0 {
			t.Errorf("it was changed: %v %v", err, done)
		}
		changed := run(m, m.previewChange(kubernetes.Change{Title: "x"}))
		want(t, pressAll(changed, "y"), "Nothing was changed")
	}
	if len(done) > 0 {
		t.Errorf("changed: %v", done)
	}
}
