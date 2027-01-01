// Package demo is a made-up cluster. With it you can try uhoh, or work on it,
// without a real one. Nothing here touches a network.
package demo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// Cluster answers the same questions as a real cluster.
type Cluster struct {
	started time.Time
	pods    []kubernetes.Pod
}

const breaksAfter = 45 * time.Second

// workload is one Deployment, StatefulSet or DaemonSet with its pods.
type workload struct {
	namespace, name, resource string
	pods                      int
	image                     string
	state                     string // of the first pod, if it isn't Running
	restarts                  int
	kind, port                string
	cpu, memory               int64 // in thousandths of a core and in MB
	risks                     kubernetes.Risk
}

var workloads = []workload{
	{namespace: "shop", name: "web", resource: "deployments", pods: 4, image: "example.com/shop/web:2.8.1", cpu: 120, memory: 180},
	{namespace: "shop", name: "checkout", resource: "deployments", pods: 3, image: "example.com/shop/checkout:4.1.0", state: "CrashLoopBackOff", restarts: 17, cpu: 90, memory: 210},
	{namespace: "shop", name: "search", resource: "deployments", pods: 2, image: "example.com/shop/search:1.9.3", cpu: 340, memory: 730, risks: kubernetes.NoMemoryLimit | kubernetes.MayBeRoot},
	{namespace: "shop", name: "orders-db", resource: "statefulsets", pods: 2, image: "postgres:17.2", kind: "postgres", port: "5432", cpu: 210, memory: 890},
	{namespace: "shop", name: "cart-cache", resource: "statefulsets", pods: 1, image: "valkey/valkey:8.1", kind: "redis", port: "6379", cpu: 35, memory: 260},
	{namespace: "payments", name: "ledger", resource: "deployments", pods: 2, image: "example.com/payments/ledger:3.0.2", cpu: 150, memory: 320},
	{namespace: "payments", name: "fraud-check", resource: "deployments", pods: 2, image: "example.com/payments/fraud:0.7.0", state: "ImagePullBackOff", cpu: 80, memory: 400, risks: kubernetes.Root},
	{namespace: "payments", name: "ledger-db", resource: "statefulsets", pods: 1, image: "postgis/postgis:16-3.4", kind: "postgres", port: "5433", cpu: 110, memory: 640},
	{namespace: "accounts", name: "login", resource: "deployments", pods: 3, image: "example.com/accounts/login:5.2.0", cpu: 60, memory: 150},
	{namespace: "accounts", name: "sessions", resource: "statefulsets", pods: 1, image: "redis:8.0", kind: "redis", port: "16379", cpu: 25, memory: 90},
	{namespace: "accounts", name: "mailer", resource: "deployments", pods: 1, image: "example.com/accounts/mailer:latest", state: "Pending", risks: kubernetes.NoMemoryLimit | kubernetes.NoHealthCheck | kubernetes.LatestImage},
	{namespace: "monitoring", name: "metrics", resource: "statefulsets", pods: 2, image: "example.com/metrics:3.1.0", cpu: 410, memory: 1900},
	{namespace: "monitoring", name: "node-agent", resource: "daemonsets", pods: 3, image: "example.com/agent:1.12.0", cpu: 20, memory: 45, risks: kubernetes.NoHealthCheck | kubernetes.Privileged | kubernetes.HostFiles | kubernetes.Root},
	{namespace: "ingress", name: "gateway", resource: "deployments", pods: 2, image: "example.com/gateway:1.31.0", cpu: 70, memory: 120, risks: kubernetes.HostNetwork},
}

var nodes = []string{"node-a", "node-b", "node-c"}

const megabyte = 1 << 20

// New makes the cluster. The time decides how old everything is.
func New(now time.Time) *Cluster {
	c := &Cluster{started: now}
	for i, w := range workloads {
		for n := range w.pods {
			p := kubernetes.Pod{
				Namespace: w.namespace, Name: podName(w, n), State: "Running", Ready: "1/1", Kind: classify.App, Port: w.port,
				Image: w.image, Node: nodes[(i+n)%len(nodes)], Created: now.Add(-age(i) - time.Duration(n)*time.Minute), Containers: w.name,
				Requests: kubernetes.Amount{CPU: w.cpu, Memory: w.memory * megabyte},
				Promised: kubernetes.Amount{CPU: w.cpu, Memory: w.memory * megabyte},
				Limits:   kubernetes.Amount{CPU: 4 * w.cpu, Memory: 2 * w.memory * megabyte},
			}
			kind := map[string]string{"deployments": "Deployment", "statefulsets": "StatefulSet", "daemonsets": "DaemonSet"}[w.resource]
			p.Owner, p.Risks = kind+"/"+w.name, w.risks
			if w.resource == "deployments" {
				p.Version = w.name + "-7c9fd"
			}
			if w.risks.Has(kubernetes.NoMemoryLimit) {
				p.Limits.Memory = 0
			}
			if w.kind != "" {
				p.Kind = w.kind
			}
			if n == 0 && w.state != "" {
				p.State, p.Ready, p.Restarts = w.state, "0/1", w.restarts
				if w.restarts == 0 {
					p.NotReadySince = p.Created.Add(20 * time.Second)
				}
			}
			c.pods = append(c.pods, p)
		}
	}
	return c
}

func age(i int) time.Duration { return time.Duration(3+i*i*7) * time.Hour }

func podName(w workload, n int) string {
	if w.resource == "statefulsets" {
		return fmt.Sprintf("%s-%d", w.name, n)
	}
	return fmt.Sprintf("%s-%s", w.name, []string{"7c9fd", "x2k8p", "m4q7z", "b6w5t"}[n%4])
}

// of finds the workload that a pod or a Service belongs to.
func of(namespace, name string) (workload, bool) {
	i := slices.IndexFunc(workloads, func(w workload) bool {
		if w.namespace != namespace {
			return false
		}
		for n := range w.pods {
			if podName(w, n) == name {
				return true
			}
		}
		return w.name == name
	})
	if i < 0 {
		return workload{}, false
	}
	return workloads[i], true
}

func (c *Cluster) ListPods(_ context.Context, namespace string) ([]kubernetes.Pod, error) {
	return c.podsWhere(func(p kubernetes.Pod) bool { return namespace == "" || p.Namespace == namespace }), nil
}

func (c *Cluster) podsWhere(keep func(kubernetes.Pod) bool) []kubernetes.Pod {
	var pods []kubernetes.Pod
	for _, p := range c.pods {
		if keep(p) {
			pods = append(pods, p)
		}
	}
	return pods
}

func (c *Cluster) WatchPods(ctx context.Context, namespace string, out chan<- kubernetes.PodUpdate) error {
	pods, _ := c.ListPods(ctx, namespace)
	select {
	case out <- kubernetes.PodUpdate{Pods: pods}:
	case <-ctx.Done():
	}
	// After a while something breaks, to show the alert.
	select {
	case <-time.After(breaksAfter):
	case <-ctx.Done():
		return nil
	}
	pods = slices.Clone(pods)
	if i := slices.IndexFunc(pods, func(p kubernetes.Pod) bool { return p.State == "Running" && p.Ready == "1/1" && p.Kind == classify.App }); i >= 0 {
		pods[i].State, pods[i].Ready, pods[i].Restarts = "CrashLoopBackOff", "0/1", 3
	}
	select {
	case out <- kubernetes.PodUpdate{Pods: pods}:
	case <-ctx.Done():
	}
	<-ctx.Done()
	return nil
}

func (c *Cluster) PodsOf(_ context.Context, _ kubernetes.Resource, namespace, name string) ([]kubernetes.Pod, error) {
	w, _ := of(namespace, name)
	return c.podsWhere(func(p kubernetes.Pod) bool {
		owner, ok := of(p.Namespace, p.Name)
		return ok && owner.namespace == w.namespace && owner.name == w.name
	}), nil
}

// Usage goes up and down slowly, so the charts have something to show.
func (c *Cluster) Usage(context.Context) (kubernetes.Usage, error) {
	seconds := time.Since(c.started).Seconds()
	used := map[string]kubernetes.Amount{}
	perNode := map[string]kubernetes.Amount{}
	for i, p := range c.pods {
		if p.State != "Running" {
			continue
		}
		wave := 1 + 0.35*math.Sin(seconds/20+float64(i))
		a := kubernetes.Amount{CPU: int64(float64(p.Requests.CPU) * wave), Memory: int64(float64(p.Requests.Memory) * (0.9 + wave/10))}
		used[p.Namespace+"/"+p.Name] = a
		n := perNode[p.Node]
		perNode[p.Node] = kubernetes.Amount{CPU: n.CPU + a.CPU, Memory: n.Memory + a.Memory}
	}
	u := kubernetes.Usage{Pods: used}
	for _, name := range nodes {
		node := kubernetes.NodeUsage{Name: name, Ready: true, MaxPods: 110, Used: perNode[name], Capacity: kubernetes.Amount{CPU: 4000, Memory: 8192 * megabyte}}
		if name == "node-b" {
			node.Trouble = []string{"low on disk"}
		}
		u.Nodes = append(u.Nodes, node)
	}
	return u, nil
}

func (c *Cluster) Events(_ context.Context, namespace, name string) ([]kubernetes.Event, error) {
	var events []kubernetes.Event
	for _, p := range c.pods {
		if namespace != "" && p.Namespace != namespace || name != "" && p.Name != name {
			continue
		}
		add := func(reason, message string, count int, ago time.Duration) {
			events = append(events, kubernetes.Event{Namespace: p.Namespace, Object: "pod/" + p.Name, Warning: true, Reason: reason, Message: message, Count: count, Last: c.started.Add(-ago)})
		}
		switch p.State {
		case "CrashLoopBackOff":
			add("BackOff", "Back-off restarting failed container", 84, time.Minute)
		case "ImagePullBackOff":
			add("Failed", "Failed to pull image "+p.Image+": not found", 31, 4*time.Minute)
		case "Pending":
			add("FailedScheduling", "0/3 nodes are available: 3 Insufficient memory", 12, 9*time.Minute)
		}
	}
	return events, nil
}

func (c *Cluster) Warnings(ctx context.Context, namespace string) ([]kubernetes.Event, error) {
	return c.Events(ctx, namespace, "")
}

func (c *Cluster) DeploymentHistory(_ context.Context, namespace, name string) ([]kubernetes.Revision, error) {
	w, ok := of(namespace, name)
	if !ok {
		return nil, nil
	}
	image, _, _ := strings.Cut(w.image, ":")
	return []kubernetes.Revision{
		{Number: 3, When: c.started.Add(-3 * time.Hour), What: w.image, Current: true},
		{Number: 2, When: c.started.Add(-50 * time.Hour), What: image + ":0.6.1"},
		{Number: 1, When: c.started.Add(-400 * time.Hour), What: image + ":0.6.0"},
	}, nil
}

func (c *Cluster) HelmHistory(context.Context, string, string) ([]kubernetes.Revision, error) {
	return []kubernetes.Revision{{Number: 1, When: c.started.Add(-400 * time.Hour), What: "deployed", Current: true}}, nil
}

func (c *Cluster) Containers(_ context.Context, namespace, pod string) ([]string, error) {
	w, ok := of(namespace, pod)
	if !ok {
		return nil, fmt.Errorf("get pod %s: not found", pod)
	}
	return []string{w.name}, nil
}

func (c *Cluster) Connected(_ context.Context, namespace, pod string) ([]kubernetes.Link, error) {
	w, ok := of(namespace, pod)
	if !ok {
		return nil, nil
	}
	return []kubernetes.Link{
		{Group: "Managed by", Name: strings.TrimSuffix(w.resource, "s") + "/" + w.name},
		{Group: "Reached through", Name: "service/" + w.name, Note: "port 80"},
		{Group: "Needs", Name: "configmap/" + w.name + "-settings"},
		{Group: "Needs", Name: "secret/" + w.name + "-login", Note: "not found", Missing: w.state == "CrashLoopBackOff"},
	}, nil
}

func (c *Cluster) Ports(context.Context, string, string) ([]kubernetes.Port, error) {
	return nil, errNoNetwork
}

func (c *Cluster) AllResources(context.Context) ([]kubernetes.Resource, error) { return nil, nil }

var (
	errNoNetwork = errors.New("this is the demo, so there is nothing to connect to")
	errNoChange  = errors.New("this is the demo, so nothing was changed")
)

func (c *Cluster) DialPod(context.Context, string, string, int) (net.Conn, error) {
	return nil, errNoNetwork
}

func (c *Cluster) DialSocket(context.Context, string, string, kubernetes.Database) (*kubernetes.Socket, error) {
	return nil, errNoNetwork
}

func (c *Cluster) FindDatabase(_ context.Context, namespace, pod string) (kubernetes.Database, error) {
	w, ok := of(namespace, pod)
	if !ok || w.kind == "" {
		return kubernetes.Database{}, fmt.Errorf("pod %s has no database", pod)
	}
	db := kubernetes.Database{Kind: w.kind, Container: w.name, Source: kubernetes.Set}
	_, err := fmt.Sscan(w.port, &db.Port)
	return db, err
}

func (c *Cluster) Images(_ context.Context, _ kubernetes.Resource, namespace, name string) ([][2]string, error) {
	w, _ := of(namespace, name)
	return [][2]string{{w.name, w.image}}, nil
}

func (c *Cluster) Editable(ctx context.Context, r kubernetes.Resource, namespace, name string) (string, error) {
	return c.YAML(ctx, r, namespace, name)
}

func (c *Cluster) RollBack(context.Context, string, string, int) (kubernetes.Change, error) {
	return kubernetes.Change{}, errNoChange
}

// Preview shows what a change looks like. Apply then refuses.
func (c *Cluster) Preview(_ context.Context, change kubernetes.Change) (kubernetes.Preview, error) {
	p := kubernetes.Preview{Warnings: []string{"This is the demo: nothing will really change"}}
	if change.Delete {
		return p, nil
	}
	w, _ := of(change.Namespace, change.Name)
	p.Diff = []string{"--- before", "+++ after", "@@ -4,3 +4,3 @@", " spec:", fmt.Sprintf("-  replicas: %d", w.pods), "+  # " + change.Title}
	return p, nil
}

func (c *Cluster) Apply(context.Context, kubernetes.Change, kubernetes.Preview) error {
	return errNoChange
}
