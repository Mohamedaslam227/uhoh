package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Amount is CPU in thousandths of a core, and memory in bytes.
type Amount struct {
	CPU, Memory int64
}

type NodeUsage struct {
	Name           string
	Ready          bool
	Used, Capacity Amount
	MaxPods        int64
	Trouble        []string // such as "low on disk", the worst first
}

// Usage is what the cluster uses right now.
type Usage struct {
	Nodes []NodeUsage
	Pods  map[string]Amount // by "namespace/name"
}

// Total adds up all nodes.
func (u Usage) Total() (used, capacity Amount) {
	for _, n := range u.Nodes {
		used.CPU += n.Used.CPU
		used.Memory += n.Used.Memory
		capacity.CPU += n.Capacity.CPU
		capacity.Memory += n.Capacity.Memory
	}
	return used, capacity
}

type metricsList struct {
	Items []struct {
		Metadata   metav1.ObjectMeta   `json:"metadata"`
		Usage      corev1.ResourceList `json:"usage"`
		Containers []struct {
			Usage corev1.ResourceList `json:"usage"`
		} `json:"containers"`
	} `json:"items"`
}

// Usage reads CPU and memory. It needs metrics-server in the cluster. Without it, the
// answer still has the nodes, next to the error.
func (c *Cluster) Usage(ctx context.Context) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	nodes, noMetrics, err := c.nodeUsage(ctx)
	if noMetrics != nil {
		return Usage{Nodes: nodes}, noMetrics
	}
	if err != nil {
		return Usage{}, err
	}
	var pods metricsList
	if err := c.metrics(ctx, "pods", &pods); err != nil {
		return Usage{Nodes: nodes}, err
	}
	usage := Usage{Nodes: nodes, Pods: map[string]Amount{}}
	for _, p := range pods.Items {
		var total Amount
		for _, container := range p.Containers {
			a := amount(container.Usage)
			total.CPU += a.CPU
			total.Memory += a.Memory
		}
		usage.Pods[p.Metadata.Namespace+"/"+p.Metadata.Name] = total
	}
	return usage, nil
}

func (c *Cluster) metrics(ctx context.Context, what string, into *metricsList) error {
	data, err := c.rest.Get().AbsPath("/apis/metrics.k8s.io/v1beta1", what).SetHeader("Accept", "application/json").DoRaw(ctx)
	if err != nil {
		return fmt.Errorf("read %s usage: %w", what, err)
	}
	return json.Unmarshal(data, into)
}

func amount(list corev1.ResourceList) Amount {
	get := func(name corev1.ResourceName) *resource.Quantity { q := list[name]; return &q }
	return Amount{CPU: get(corev1.ResourceCPU).MilliValue(), Memory: get(corev1.ResourceMemory).Value()}
}
