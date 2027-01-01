package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
)

const (
	answerTimeout = 15 * time.Second // how long a cluster may take to answer
	minWait       = time.Second
	maxWait       = 30 * time.Second
	pageSize      = 500
)

// follow keeps a watch open and sends every change until ctx is cancelled.
//
// It first lists all pods. The list comes with a version number, and the watch
// continues from exactly that version, so nothing is missed in between.
func (c *Cluster) follow(ctx context.Context, namespace string, changes chan<- change) {
	version := "" // empty means: list everything first
	wait := minWait

	for ctx.Err() == nil {
		started := time.Now()
		var err error
		version, err = c.followOnce(ctx, namespace, version, changes)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > maxWait {
			wait = minWait // it worked for a while, so this is a new problem
		}

		var status apierrors.APIStatus
		switch {
		case err == nil:
			// The server closes every watch after some minutes. Continue where we were.
		case apierrors.IsResourceExpired(err) || apierrors.IsGone(err):
			version = "" // the cluster forgot that version, so list again
		case errors.As(err, &status):
			version = "" // the cluster refused, for example a missing permission
			fallthrough
		default:
			if !send(ctx, changes, change{kind: trouble, err: err}) {
				return
			}
		}

		// Retry less and less often. The random part stops many clusters from
		// retrying at the same moment.
		select {
		case <-time.After(wait/2 + rand.N(wait/2)):
		case <-ctx.Done():
			return
		}
		if err == nil {
			wait = minWait
		} else {
			wait = min(wait*2, maxWait)
		}
	}
}

// followOnce runs one watch until it ends. It returns the last version it saw.
func (c *Cluster) followOnce(ctx context.Context, namespace, version string, changes chan<- change) (string, error) {
	// Cancelled when we return, which also closes the connection.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if version == "" {
		pods, listed, err := c.listForWatch(ctx, namespace)
		if err != nil {
			return "", err
		}
		version = listed
		if !send(ctx, changes, change{kind: replaceAll, pods: pods}) {
			return version, ctx.Err()
		}
	}

	// The time limit covers only opening the watch. An open watch may be silent.
	noAnswer := errors.New("the cluster did not answer")
	openCtx, giveUp := context.WithCancelCause(ctx)
	defer giveUp(nil)
	timer := time.AfterFunc(answerTimeout, func() { giveUp(noAnswer) })
	watcher, err := c.client.CoreV1().Pods(namespace).Watch(openCtx, metav1.ListOptions{
		ResourceVersion:     version,
		AllowWatchBookmarks: true, // the cluster tells us the newest version now and then
	})
	timer.Stop()
	if err == nil && openCtx.Err() != nil {
		watcher.Stop()
		err = openCtx.Err()
	}
	if err != nil {
		if context.Cause(openCtx) == noAnswer {
			err = noAnswer
		}
		return version, fmt.Errorf("watch pods in %s: %w", c.Name, err)
	}
	defer watcher.Stop()

	if !send(ctx, changes, change{kind: connected}) {
		return version, ctx.Err()
	}

	for {
		var event watch.Event
		var open bool
		select {
		case <-ctx.Done():
			return version, ctx.Err()
		case event, open = <-watcher.ResultChan():
			if !open {
				return version, nil
			}
		}

		if event.Type == watch.Error {
			return version, apierrors.FromObject(event.Object)
		}
		pod, ok := event.Object.(*corev1.Pod)
		if !ok {
			continue
		}
		version = pod.ResourceVersion

		var ch change
		switch event.Type {
		case watch.Added, watch.Modified:
			ch = change{kind: put, pod: podFrom(pod)}
		case watch.Deleted:
			ch = change{kind: remove, pod: podFrom(pod)}
		default:
			continue // a bookmark only carries the version
		}
		if !send(ctx, changes, ch) {
			return version, ctx.Err()
		}
	}
}

// listForWatch lists pods in pages, so a huge cluster never arrives in one piece.
func (c *Cluster) listForWatch(ctx context.Context, namespace string) ([]Pod, string, error) {
	var pods []Pod
	opts := metav1.ListOptions{Limit: pageSize}
	for {
		pageCtx, cancel := context.WithTimeout(ctx, answerTimeout)
		list, err := c.client.CoreV1().Pods(namespace).List(pageCtx, opts)
		cancel()
		if err != nil {
			return nil, "", fmt.Errorf("list pods in %s: %w", c.Name, err)
		}
		for i := range list.Items {
			pods = append(pods, podFrom(&list.Items[i]))
		}
		if list.Continue == "" {
			return pods, list.ResourceVersion, nil
		}
		opts.Continue = list.Continue
	}
}

// podFrom keeps the small part we show. The full pod is then freed.
func podFrom(p *corev1.Pod) Pod {
	requests, limits := asked(p)
	return Pod{
		Namespace:     p.Namespace,
		Name:          p.Name,
		State:         stateOf(p),
		Ready:         readyOf(p),
		Restarts:      restartsOf(p),
		Kind:          kindOf(p),
		Image:         imageOf(p),
		Node:          p.Spec.NodeName,
		Created:       p.CreationTimestamp.Time,
		Requests:      requests,
		Limits:        limits,
		Done:          p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed,
		Promised:      promisedTo(p),
		Port:          portOf(p),
		Owner:         workloadOf(p),
		Version:       versionOf(p),
		NotReadySince: notReadySince(p),
		Risks:         risksOf(p),

		Containers: strings.Join(containersOf(p), " "),
	}
}

// send delivers a change, or gives up when ctx is cancelled. Without the second
// case, this goroutine would wait forever for a screen that is already closed.
func send(ctx context.Context, changes chan<- change, c change) bool {
	select {
	case changes <- c:
		return true
	case <-ctx.Done():
		return false
	}
}
