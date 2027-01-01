package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// checkCluster gives each look the next list of pods, and then keeps the last.
type checkCluster struct {
	fakeCluster
	looks  *[][]kubernetes.Pod
	tables map[string]kubernetes.Table
	refuse string // the kind we may not see
}

func (c checkCluster) ListPods(context.Context, string) ([]kubernetes.Pod, error) {
	now := (*c.looks)[0]
	if len(*c.looks) > 1 {
		*c.looks = (*c.looks)[1:]
	}
	return now, nil
}

func (c checkCluster) List(_ context.Context, r kubernetes.Resource, _ string) (kubernetes.Table, error) {
	if r.Name == c.refuse {
		return kubernetes.Table{}, errors.New("forbidden")
	}
	return c.tables[r.Name], nil
}

func TestCheck(t *testing.T) {
	good, bad, slow := pod("shop", "web", "Running"), pod("shop", "api", "CrashLoopBackOff"), pod("shop", "job", "Pending")
	table := func(column, cell string) map[string]kubernetes.Table {
		return map[string]kubernetes.Table{"services": {Columns: []kubernetes.Column{{Name: "Name"}, {Name: column}},
			Rows: []kubernetes.Row{{Namespace: "shop", Name: "front", Cells: []string{"front", cell}}}}}
	}
	type looks = [][]kubernetes.Pod
	for name, tt := range map[string]struct {
		cluster   checkCluster
		namespace string
		wait      time.Duration
		code      int
		want      []string
	}{
		"fine":             {checkCluster{looks: &looks{{good}}}, "", 0, CheckPassed, []string{"OK: nothing is broken in prod, 1 pod\n"}},
		"broken":           {checkCluster{looks: &looks{{good, bad}}}, "", 0, CheckFailed, []string{"✗ pod shop/api  keeps crashing", "FAILED: 1 problem in prod"}},
		"starting":         {checkCluster{looks: &looks{{good, slow}}}, "", 0, CheckPassed, []string{"◌ pod shop/job", "1 still starting (use -wait"}},
		"never ready":      {checkCluster{looks: &looks{{good, slow}}}, "", 30 * time.Millisecond, CheckFailed, []string{"FAILED: 1 not ready after 30ms"}},
		"ready in time":    {checkCluster{looks: &looks{{bad}, {slow}, {good}}}, "", 20 * time.Second, CheckPassed, []string{"OK: nothing is broken"}},
		"a dead Service":   {checkCluster{looks: &looks{{good}}, tables: table(kubernetes.PodsReadyColumn, "0/2")}, "", 0, CheckFailed, []string{"✗ service shop/front  0/2 pods ready"}},
		"no pods":          {checkCluster{looks: &looks{{}}}, "typo", 0, CheckUnknown, []string{"there are none", "UNKNOWN: some of prod, namespace typo"}},
		"not allowed":      {checkCluster{looks: &looks{{good}}, refuse: "services"}, "", 0, CheckUnknown, []string{"? could not check Services: forbidden"}},
		"not all is known": {checkCluster{looks: &looks{{good}}, tables: table(kubernetes.PodsReadyColumn, "?")}, "", 0, CheckUnknown, []string{"did not tell everything"}},
		"broken is enough": {checkCluster{looks: &looks{{bad}}, refuse: "services"}, "", 0, CheckFailed, []string{"could not check Services", "FAILED"}},
		"nodes, one space": {checkCluster{looks: &looks{{good}}, refuse: "nodes"}, "shop", 0, CheckPassed, []string{"OK"}},
		"nodes, all":       {checkCluster{looks: &looks{{good}}, refuse: "nodes"}, "", 0, CheckUnknown, []string{"could not check Nodes"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := CheckOptions{Cluster: "prod", Namespace: tt.namespace, Wait: tt.wait}
			var out, progress strings.Builder
			code := Check(t.Context(), tt.cluster, o, &progress).Report(&out, o)
			if code != tt.code {
				t.Errorf("exit %d, want %d:\n%s", code, tt.code, out.String())
			}
			for _, part := range tt.want {
				if !strings.Contains(out.String(), part) {
					t.Errorf("%q is missing in:\n%s", part, out.String())
				}
			}
			if (progress.Len() > 0) != (tt.wait > 0) {
				t.Errorf("progress: %q", progress.String())
			}
		})
	}
}
