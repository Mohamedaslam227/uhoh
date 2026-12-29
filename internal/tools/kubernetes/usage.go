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

// Usage reads CPU and memory. It needs metrics-server in the cluster.
func (c *Cluster) Usage(ctx context.Context) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	var nodes, pods metricsList
	if err := c.metrics(ctx, "nodes", &nodes); err != nil {
		return Usage{}, err
	}
	if err := c.metrics(ctx, "pods", &pods); err != nil {
		return Usage{}, err
	}
	list, err := c.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return Usage{}, fmt.Errorf("list nodes: %w", err)
	}

	used := map[string]Amount{}
	for _, n := range nodes.Items {
		used[n.Metadata.Name] = amount(n.Usage)
	}
	usage := Usage{Pods: map[string]Amount{}}
	for i := range list.Items {
		n := &list.Items[i]
		ready := false
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady {
				ready = cond.Status == corev1.ConditionTrue
			}
		}
		usage.Nodes = append(usage.Nodes, NodeUsage{n.Name, ready, used[n.Name], amount(n.Status.Allocatable)})
	}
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
