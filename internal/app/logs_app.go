package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	podMark    = "\x1f" // between the pod and its line. A log line never contains it.
	mostPods   = 20     // more streams would be hard on the cluster, and on you
	findPods   = 5 * time.Second
	firstWait  = 600 * time.Millisecond // for the old lines of all pods
	mergeEvery = 200 * time.Millisecond
)

// splitPod takes the pod off a line, if it has one.
func splitPod(text string) (pod, line string) {
	if pod, line, ok := strings.Cut(text, podMark); ok {
		return pod, line
	}
	return "", text
}

// openAppLogs shows the logs of all pods of a Deployment, a Service and so on.
func (m *Model) openAppLogs(r kubernetes.Resource, namespace, name string) tea.Cmd {
	m.logs = &logView{namespace: namespace, pod: name, app: r, match: -1, logStream: logStream{cancel: func() {}}}
	return m.startStream(0)
}

// appReader follows every pod of an app, also pods that start later. Lines of
// different pods arrive mixed up, so we sort a little at a time before saving.
func (m *Model) appReader(ctx context.Context, store *logstore.Store, feed *logFeed, tail int) func() {
	v, source := m.logs, m.source
	resource, namespace, name := v.app, v.namespace, v.pod
	return func() {
		var mu sync.Mutex
		var waiting []logstore.Line
		go func() {
			wait := firstWait
			for {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return
				}
				wait = mergeEvery
				mu.Lock()
				lines := waiting
				waiting = nil
				mu.Unlock()
				slices.SortStableFunc(lines, func(a, b logstore.Line) int { return a.Time.Compare(b.Time) })
				for _, line := range lines {
					feed.save(store, line)
				}
			}
		}()

		following := map[string]bool{}
		for ctx.Err() == nil {
			pods, err := source.PodsOf(ctx, resource, namespace, name)
			switch {
			case err != nil:
				feed.setStatus("", err.Error(), true)
			case len(pods) == 0:
				feed.setStatus("", "it has no pods right now", true)
			case len(pods) > mostPods:
				feed.setStatus("", "showing 20 of its pods", false)
			default:
				feed.setStatus("", "", false)
			}
			for _, p := range pods {
				if following[p.Name] || len(following) >= mostPods || p.Containers == "" {
					continue
				}
				following[p.Name] = true
				short := strings.TrimPrefix(p.Name, name+"-")
				go func() {
					source.StreamLogs(ctx, kubernetes.LogQuery{Namespace: namespace, Pod: p.Name, Container: p.ContainerNames()[0], Tail: tail}, kubernetes.LogOutput{
						Line: func(when time.Time, text string) {
							mu.Lock()
							defer mu.Unlock()
							waiting = append(waiting, logstore.Line{Time: when, Text: short + podMark + text})
						},
						Status: func(text string, problem bool) { feed.setStatus(short, text, problem) },
					})
					feed.setStatus(short, "", false) // it is gone or finished, which is normal
				}()
			}
			select {
			case <-time.After(findPods):
			case <-ctx.Done():
			}
		}
	}
}
