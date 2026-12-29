package kubernetes

import (
	"context"
	"maps"
	"slices"
	"time"
)

// PodUpdate is the whole pod list at one moment. If Err is set, the connection
// has a problem and Pods is the last list we know.
type PodUpdate struct {
	Pods []Pod
	Err  error
}

// WatchPods sends the pod list to out each time it changes, until ctx is cancelled.
func (c *Cluster) WatchPods(ctx context.Context, namespace string, out chan<- PodUpdate) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // when collect returns, follow stops too

	changes := make(chan change)
	go c.follow(ctx, namespace, changes)
	return collect(ctx, changes, out)
}

type changeKind int

const (
	replaceAll changeKind = iota // a fresh list of everything
	put                          // one pod is new or changed
	remove                       // one pod is gone
	connected                    // the watch is open
	trouble                      // the connection has a problem
)

// change is one piece of news from follow.
type change struct {
	kind changeKind
	pods []Pod
	pod  Pod
	err  error
}

// apply updates the pods we know and returns the connection problem, if any.
func (c change) apply(pods map[string]Pod) error {
	key := c.pod.Namespace + "/" + c.pod.Name
	switch c.kind {
	case replaceAll:
		clear(pods)
		for _, p := range c.pods {
			pods[p.Namespace+"/"+p.Name] = p
		}
	case put:
		pods[key] = c.pod
	case remove:
		delete(pods, key)
	}
	return c.err
}

// collect gathers changes and sends the pod list at most 10 times a second.
func collect(ctx context.Context, changes <-chan change, out chan<- PodUpdate) error {
	pods := map[string]Pod{}
	var problem error
	changed := false

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case ch := <-changes:
			problem = ch.apply(pods)
			changed = true

		case <-ticker.C:
			if !changed {
				continue
			}
			update := PodUpdate{
				Pods: slices.Collect(maps.Values(pods)),
				Err:  problem,
			}
			select {
			case out <- update:
				changed = false
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}
