package demo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// List makes the tables that kubectl would print. What isn't here is empty.
func (c *Cluster) List(ctx context.Context, r kubernetes.Resource, namespace string) (kubernetes.Table, error) {
	var t kubernetes.Table
	columns := func(names ...string) {
		for _, n := range names {
			t.Columns = append(t.Columns, kubernetes.Column{Name: n})
		}
	}
	add := func(ns, name string, created time.Time, cells ...string) {
		if namespace == "" || ns == namespace || ns == "" {
			t.Rows = append(t.Rows, kubernetes.Row{Namespace: ns, Name: name, UID: ns + "/" + name, Created: created, Cells: cells})
		}
	}

	switch r.Name {
	case "deployments", "statefulsets", "daemonsets":
		columns("Name", "Ready", "Age")
	case "services":
		columns("Name", "Type", "Cluster-IP", "Port(s)", "Age")
		t.Columns = append(t.Columns, kubernetes.Column{Name: "Selector", Wide: true})
	case "configmaps", "secrets":
		columns("Name", "Data", "Age")
	case "namespaces", "nodes":
		columns("Name", "Status", "Age")
	case kubernetes.Changes.Name:
		columns("When", "What", "Object", "Details")
	case kubernetes.Events.Name:
		columns("Last seen", "Type", "Reason", "Object", "Times", "Message")
		events, err := c.Events(ctx, namespace, "")
		for _, e := range events {
			add(e.Namespace, e.Object, e.Last, c.age(e.Last), "Warning", e.Reason, e.Object, fmt.Sprint(e.Count), e.Message)
		}
		return t, err
	case kubernetes.CronJobs.Name:
		columns("Name", "Schedule", "Age")
		runs := map[string]kubernetes.Runs{}
		for _, j := range []struct {
			namespace, name, schedule string
			runs                      kubernetes.Runs
		}{
			{"shop", "daily-report", "0 6 * * *", kubernetes.Runs{State: "fine"}},
			{"shop", "orders-backup", "0 3 * * *", kubernetes.Runs{State: kubernetes.FailedRun, Problem: "Job has reached the specified backoff limit, last success 2d ago"}},
			{"payments", "close-the-books", "0 * * * *", kubernetes.Runs{State: kubernetes.LateRun + " 3h", Problem: "It had to start 3h ago, last success 4h ago"}},
			{"accounts", "newsletter", "0 9 * * 1", kubernetes.Runs{State: "paused"}},
		} {
			created := c.started.Add(-1500 * time.Hour)
			add(j.namespace, j.name, created, j.name, j.schedule, c.age(created))
			runs[j.namespace+"/"+j.name] = j.runs
		}
		return kubernetes.WithRuns(t, runs), nil
	default:
		columns("Name", "Age")
		return t, nil
	}
	if r.Name == "nodes" {
		for _, n := range nodes {
			created := c.started.Add(-2000 * time.Hour)
			add("", n, created, n, "Ready", c.age(created))
		}
		usage, err := c.Usage(ctx)
		return kubernetes.WithPressure(t, usage.Nodes), err
	}

	seen, behind, rollouts := map[string]bool{}, map[string]kubernetes.Behind{}, map[string]kubernetes.Rollout{}
	for i, w := range workloads {
		created := c.started.Add(-age(i))
		old := c.age(created)
		switch r.Name {
		case w.resource:
			ready := w.pods
			if w.state != "" {
				ready--
			}
			add(w.namespace, w.name, created, w.name, fmt.Sprintf("%d/%d", ready, w.pods), old)
			rollout := kubernetes.Rollout{State: "done"}
			if w.state != "" && w.state != "CrashLoopBackOff" { // the crashing one worked at first
				rollout = kubernetes.Rollout{State: fmt.Sprintf("%s at 1/%d", kubernetes.StuckRollout, w.pods), Problem: "ReplicaSet \"" + w.name + "-7c9fd\" has timed out progressing."}
			}
			rollouts[w.namespace+"/"+w.name] = rollout
		case "services":
			add(w.namespace, w.name, created, w.name, "ClusterIP", fmt.Sprintf("192.0.2.%d", i+10), "80/TCP", old, "app="+w.name)
			b := kubernetes.Behind{Ready: w.pods, Total: w.pods}
			if w.state != "" {
				b.Ready--
			}
			behind[w.namespace+"/"+w.name] = b
		case "configmaps":
			add(w.namespace, w.name+"-settings", created, w.name+"-settings", "3", old)
		case "secrets":
			if w.state != "CrashLoopBackOff" {
				add(w.namespace, w.name+"-login", created, w.name+"-login", "2", old)
			}
		case "namespaces":
			if !seen[w.namespace] {
				seen[w.namespace] = true
				add("", w.namespace, created, w.namespace, "Active", old)
			}
		case kubernetes.Changes.Name:
			if w.resource == "deployments" {
				image, version, _ := strings.Cut(w.image[strings.LastIndex(w.image, "/")+1:], ":")
				before := len(t.Rows)
				add(w.namespace, w.name, created, old+" ago", "new version", w.name, fmt.Sprintf("%s:0.6.1 → %s:%s", image, image, version))
				if len(t.Rows) > before {
					t.Rows[before].Labels = map[string]string{kubernetes.VersionLabel: w.name + "-7c9fd"}
				}
			}
		}
	}
	if r.Name == kubernetes.Services.Name {
		created := c.started.Add(-3000 * time.Hour)
		add("shop", "old-web", created, "old-web", "ClusterIP", "192.0.2.99", "80/TCP", c.age(created), "app=old-web")
		t = kubernetes.WithPodsReady(t, behind)
	}
	if len(rollouts) > 0 {
		t = kubernetes.WithRollouts(t, rollouts)
	}
	return t, nil
}

func (c *Cluster) age(t time.Time) string { return kubernetes.Age(t, c.started) }

func (c *Cluster) YAML(_ context.Context, r kubernetes.Resource, namespace, name string) (string, error) {
	w, ok := of(namespace, name)
	if !ok {
		return fmt.Sprintf("kind: %s\nmetadata:\n  name: %s\n", r.Singular, name), nil
	}
	return strings.NewReplacer("KIND", r.Singular, "NAMESPACE", w.namespace, "NAME", name, "COPIES", fmt.Sprint(w.pods), "IMAGE", w.image, "APP", w.name).Replace(`kind: KIND
metadata:
  name: NAME
  namespace: NAMESPACE
  labels:
    app: APP
spec:
  replicas: COPIES
  template:
    spec:
      containers:
      - name: APP
        image: IMAGE
        envFrom:
        - configMapRef:
            name: APP-settings
`), nil
}
