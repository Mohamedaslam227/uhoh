package kubernetes

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PressureColumn says what a node runs out of, such as "low on disk".
const PressureColumn = "Pressure"

// AlmostFull starts the words for a node that is nearly full, but has no trouble yet.
const AlmostFull = "memory "

// almostFull is the share of the memory from which we warn. Kubernetes itself says
// "low on memory" only when almost nothing is left, and then it stops pods.
const almostFull = 90

// pressures are the conditions of a node that are bad news when they are true.
var pressures = []struct {
	condition corev1.NodeConditionType
	words     string
}{
	{corev1.NodeDiskPressure, "low on disk"},
	{corev1.NodeMemoryPressure, "low on memory"},
	{corev1.NodePIDPressure, "too many processes"},
	{corev1.NodeNetworkUnavailable, "no network"},
}

// nodeUsage reads the nodes. NoMetrics says why their CPU and memory are missing.
func (c *Cluster) nodeUsage(ctx context.Context) (nodes []NodeUsage, noMetrics, err error) {
	var metrics metricsList
	noMetrics = c.metrics(ctx, "nodes", &metrics)
	used := map[string]Amount{}
	for _, n := range metrics.Items {
		used[n.Metadata.Name] = amount(n.Usage)
	}

	opts := metav1.ListOptions{Limit: pageSize}
	for {
		list, err := c.client.CoreV1().Nodes().List(ctx, opts)
		if err != nil {
			return nil, noMetrics, fmt.Errorf("list nodes: %w", err)
		}
		for i := range list.Items {
			n := &list.Items[i]
			use := NodeUsage{Name: n.Name, Used: used[n.Name], Capacity: amount(n.Status.Allocatable), MaxPods: n.Status.Allocatable.Pods().Value()}
			use.Ready, use.Trouble = conditionsOf(n, use.Used.Memory, use.Capacity.Memory)
			nodes = append(nodes, use)
		}
		if opts.Continue = list.Continue; opts.Continue == "" {
			return nodes, noMetrics, nil
		}
	}
}

func conditionsOf(n *corev1.Node, used, capacity int64) (ready bool, trouble []string) {
	isTrue := map[corev1.NodeConditionType]bool{} // "unknown" is not a yes
	for _, c := range n.Status.Conditions {
		isTrue[c.Type] = c.Status == corev1.ConditionTrue
	}
	for _, p := range pressures {
		if isTrue[p.condition] {
			trouble = append(trouble, p.words)
		}
	}
	if capacity > 0 && used*100 >= capacity*almostFull && !isTrue[corev1.NodeMemoryPressure] {
		trouble = append(trouble, fmt.Sprintf("%s%d%% full", AlmostFull, used*100/capacity))
	}
	return isTrue[corev1.NodeReady], trouble
}

func (c *Cluster) nodes(ctx context.Context) (Table, error) {
	table, err := c.list(ctx, Nodes, "", "")
	if err != nil {
		return Table{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	nodes, _, _ := c.nodeUsage(ctx) // without them, the table says "?"
	return WithPressure(table, nodes), nil
}

// WithPressure adds the column, and puts nodes with trouble on top.
func WithPressure(t Table, nodes []NodeUsage) Table {
	words := map[string]string{}
	for _, n := range nodes {
		words[n.Name] = "none"
		if len(n.Trouble) > 0 {
			words[n.Name] = strings.Join(n.Trouble, ", ")
		}
	}
	return withColumn(t, min(2, len(t.Columns)), PressureColumn, func(row Row) string {
		if w, known := words[row.Name]; known {
			return w
		}
		return "?"
	}, func(value string) int {
		switch {
		case value == "none", value == "?":
			return 2
		case strings.HasPrefix(value, AlmostFull):
			return 1
		}
		return 0
	})
}
