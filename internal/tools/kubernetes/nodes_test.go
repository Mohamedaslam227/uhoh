package kubernetes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestConditionsOf(t *testing.T) {
	const yes, no, unknown = corev1.ConditionTrue, corev1.ConditionFalse, corev1.ConditionUnknown
	for name, tt := range map[string]struct {
		conditions     map[corev1.NodeConditionType]corev1.ConditionStatus
		used, capacity int64
		ready          bool
		trouble        string
	}{
		"fine":            {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": yes, "DiskPressure": no}, 50, 100, true, ""},
		"low on two":      {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": yes, "MemoryPressure": yes, "DiskPressure": yes}, 99, 100, true, "low on disk, low on memory"},
		"nearly full":     {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": yes}, 90, 100, true, "memory 90% full"},
		"just below that": {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": yes}, 89, 100, true, ""},
		"lost":            {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": unknown, "DiskPressure": unknown}, 0, 100, false, ""},
		"no metrics":      {map[corev1.NodeConditionType]corev1.ConditionStatus{"Ready": yes, "PIDPressure": yes}, 0, 0, true, "too many processes"},
	} {
		n := &corev1.Node{}
		for kind, status := range tt.conditions {
			n.Status.Conditions = append(n.Status.Conditions, corev1.NodeCondition{Type: kind, Status: status})
		}
		ready, trouble := conditionsOf(n, tt.used, tt.capacity)
		if got := strings.Join(trouble, ", "); ready != tt.ready || got != tt.trouble {
			t.Errorf("%s: ready %v with %q, want %v with %q", name, ready, got, tt.ready, tt.trouble)
		}
	}
}

// Without metrics-server we still know which nodes have trouble.
func TestNodesWithoutMetrics(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "metrics.k8s.io"):
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
		case r.URL.Path != "/api/v1/nodes":
			t.Errorf("unexpected request %s", r.URL)
		case strings.Contains(r.Header.Get("Accept"), "as=Table"):
			fmt.Fprintf(w, `{"columnDefinitions":[{"name":"Name"},{"name":"Status"},{"name":"Age"}],"rows":[%s,%s]}`,
				tableRow("", "a", "", `"a","Ready","1d"`), tableRow("", "b", "", `"b","Ready","1d"`))
		default:
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"a"},"status":{"conditions":[{"type":"Ready","status":"True"}]}},
				{"metadata":{"name":"b"},"status":{"conditions":[{"type":"Ready","status":"True"},{"type":"DiskPressure","status":"True"}]}}]}`)
		}
	})
	u, err := c.Usage(t.Context())
	if err == nil || len(u.Nodes) != 2 || len(u.Nodes[1].Trouble) != 1 {
		t.Errorf("want an error, and the nodes anyway: %+v, %v", u, err)
	}
	table, err := c.List(t.Context(), Nodes, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(table.Rows[0].Cells, "|") + " " + strings.Join(table.Rows[1].Cells, "|"); got != "b|Ready|low on disk|1d a|Ready|none|1d" {
		t.Errorf("rows: %s", got)
	}
}
