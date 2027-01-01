package kubernetes

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Changes is a timeline, put together from what the cluster still remembers.
var Changes = Resource{"Changes", "Workloads", "changes", "change", "", true}

// AllResources asks the cluster what it can list, including custom resources.
// Resources that are in the sidebar already are left out.
func (c *Cluster) AllResources(ctx context.Context) ([]Resource, error) {
	type answer struct {
		lists []*metav1.APIResourceList
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		lists, err := c.client.Discovery().ServerPreferredResources()
		done <- answer{lists, err}
	}()
	var a answer
	select {
	case a = <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// One broken extension must not hide all the others.
	if len(a.lists) == 0 && a.err != nil {
		return nil, fmt.Errorf("ask what this cluster has: %w", a.err)
	}
	known := map[string]bool{}
	for _, r := range Resources {
		known[r.Path+"/"+r.Name] = true
	}
	var found []Resource
	for _, list := range a.lists {
		base, group := "/apis/"+list.GroupVersion, strings.Split(list.GroupVersion, "/")[0]
		if !strings.Contains(list.GroupVersion, "/") {
			base, group = "/api/"+list.GroupVersion, "core"
		}
		for _, r := range list.APIResources {
			if strings.Contains(r.Name, "/") || !slices.Contains(r.Verbs, "list") || known[base+"/"+r.Name] {
				continue
			}
			found = append(found, Resource{Title: r.Kind, Group: group, Name: r.Name, Singular: strings.ToLower(r.Kind), Path: base, Namespaced: r.Namespaced})
		}
	}
	slices.SortFunc(found, func(a, b Resource) int { return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Group, b.Group)) })
	return found, nil
}

const mostChanges = 500

// FirstVersion is the oldest version that the cluster still knows.
const FirstVersion = "first kept version"

// worthTelling are events about a change, not about daily work.
var worthTelling = map[string]string{
	"SuccessfulRescale": "scaled", "NodeNotReady": "node lost", "NodeReady": "node back", "Evicted": "evicted", "OOMKilling": "out of memory",
}

func (c *Cluster) changes(ctx context.Context, namespace string) (Table, error) {
	table := Table{Columns: []Column{{Name: "When"}, {Name: "What"}, {Name: "Object"}, {Name: "Details"}}}
	add := func(namespace, name, what, details string, when time.Time) {
		table.Rows = append(table.Rows, Row{Namespace: namespace, Name: name, Created: when,
			Cells: []string{Age(when, time.Now()) + " ago", what, name, details}})
	}

	// Every new version of a Deployment makes a ReplicaSet, and old ones are kept.
	sets, err := c.list(ctx, Resource{Name: "replicasets", Path: "/apis/apps/v1", Namespaced: true}, namespace, "")
	if err != nil {
		return Table{}, err
	}
	images := slices.IndexFunc(sets.Columns, func(col Column) bool { return col.Name == "Images" })
	imageOf := func(r Row) string {
		if images < 0 || images >= len(r.Cells) {
			return ""
		}
		return r.Cells[images]
	}
	owners := map[string][]Row{}
	for _, r := range sets.Rows {
		if r.Owner != "" {
			owners[r.Namespace+"/"+r.Owner] = append(owners[r.Namespace+"/"+r.Owner], r)
		}
	}
	for _, versions := range owners {
		slices.SortFunc(versions, func(a, b Row) int { return a.Created.Compare(b.Created) })
		for i, r := range versions {
			what, details := "new version", "settings changed, same image"
			switch {
			case i == 0:
				what, details = FirstVersion, imageOf(r)
			case imageOf(r) != imageOf(versions[i-1]):
				details = shortImages(imageOf(versions[i-1])) + " → " + shortImages(imageOf(r))
			}
			add(r.Namespace, r.Owner, what, details, r.Created)
			table.Rows[len(table.Rows)-1].Labels = map[string]string{VersionLabel: r.Name}
		}
	}

	// These two need more permissions. Without them the rest is still useful.
	if releases, err := c.helmRevisions(ctx, namespace, ""); err == nil {
		for _, rows := range releases {
			for _, r := range rows {
				add(r.Namespace, "helm/"+r.Labels["name"], "helm revision "+r.Labels["version"], r.Labels["status"], r.Created)
			}
		}
	}
	if events, err := c.Events(ctx, namespace, ""); err == nil {
		for _, e := range events {
			if what := worthTelling[e.Reason]; what != "" {
				add(e.Namespace, e.Object, what, e.Message, e.Last)
			}
		}
	}
	slices.SortStableFunc(table.Rows, func(a, b Row) int {
		return cmp.Or(b.Created.Compare(a.Created), cmp.Compare(a.Namespace+a.Name, b.Namespace+b.Name))
	})
	table.Rows = table.Rows[:min(len(table.Rows), mostChanges)]
	return table, nil
}

// shortImages leaves out the registry, which is long and rarely changes.
func shortImages(list string) string {
	images := strings.Split(list, ",")
	for i, image := range images {
		images[i] = image[strings.LastIndex(image, "/")+1:]
	}
	return strings.Join(images, ", ")
}

// Port is a port that a container says it uses.
type Port struct {
	Name   string
	Number int
}

// Ports lists the ports of a pod.
func (c *Cluster) Ports(ctx context.Context, namespace, pod string) ([]Port, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	p, err := c.client.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get pod %s: %w", pod, err)
	}
	var ports []Port
	for _, container := range p.Spec.Containers {
		for _, port := range container.Ports {
			if port.Protocol == corev1.ProtocolTCP || port.Protocol == "" {
				ports = append(ports, Port{cmp.Or(port.Name, container.Name), int(port.ContainerPort)})
			}
		}
	}
	return ports, nil
}

// asked adds up what a pod's containers ask for, and their limits. A limit is 0
// when a container has none, because then the pod has none either.
func asked(pod *corev1.Pod) (requests, limits Amount) {
	noCPU, noMemory := false, false
	for _, container := range pod.Spec.Containers {
		r, l := amount(container.Resources.Requests), amount(container.Resources.Limits)
		requests.CPU += r.CPU
		requests.Memory += r.Memory
		limits.CPU += l.CPU
		limits.Memory += l.Memory
		noCPU, noMemory = noCPU || l.CPU == 0, noMemory || l.Memory == 0
	}
	if noCPU {
		limits.CPU = 0
	}
	if noMemory {
		limits.Memory = 0
	}
	return requests, limits
}
