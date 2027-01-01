package kubernetes

import (
	"context"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
)

// Pod is the small part of a Kubernetes pod that we show in a list.
type Pod struct {
	Namespace string
	Name      string
	State     string
	Ready     string // containers ready, such as "1/2"
	Restarts  int
	Kind      classify.Kind
	Image     string
	Node      string
	Created   time.Time
	Requests  Amount // what it asks for
	Limits    Amount // what it may use, or 0 without a limit

	Done     bool   // it ended, and will not start again
	Promised Amount // what its node keeps free for it, or 0 if it is done

	Port string // of a database, such as "5432", or "6379?" if we only guess it

	Owner         string    // what made it, such as "Deployment/checkout", or "" if it was made by hand
	Version       string    // the ReplicaSet of its Deployment, which has one for each version
	NotReadySince time.Time // or zero if it is ready, or if we can't tell
	Risks         Risk      // settings that can cause trouble later

	Containers string // their names, the one to show first in front, with spaces between
}

func (p Pod) ContainerNames() []string { return strings.Fields(p.Containers) }

// ListPods returns the pods in a namespace. An empty namespace means all.
func (c *Cluster) ListPods(ctx context.Context, namespace string) ([]Pod, error) {
	list, err := c.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods in %s: %w", c.Name, err)
	}

	pods := make([]Pod, 0, len(list.Items))
	for i := range list.Items {
		pods = append(pods, podFrom(&list.Items[i]))
	}
	return pods, nil
}
