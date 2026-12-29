package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// synctest runs these with a fake clock, so waiting takes no real time.

func TestCollectGroupsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		changes, out, done := make(chan change), make(chan PodUpdate), make(chan error, 1)
		go func() { done <- collect(ctx, changes, out) }()

		// 1,000 quick changes to the same pod must become one update.
		for i := range 1000 {
			select {
			case changes <- change{kind: put, pod: Pod{Name: "a", Restarts: i}}:
			case err := <-done:
				t.Fatalf("collect stopped: %v", err)
			}
		}
		if u := <-out; len(u.Pods) != 1 || u.Pods[0].Restarts != 999 {
			t.Errorf("got %+v, want one pod with 999 restarts", u.Pods)
		}

		// Nothing changed, so nothing is sent.
		select {
		case u := <-out:
			t.Errorf("sent an update without a change: %+v", u)
		case <-time.After(5 * time.Second):
		}

		changes <- change{kind: trouble, err: errors.New("network down")}
		if u := <-out; u.Err == nil || len(u.Pods) != 1 {
			t.Errorf("got %+v, want the problem and the last known pod", u)
		}

		changes <- change{kind: remove, pod: Pod{Name: "a"}}
		if u := <-out; u.Err != nil || len(u.Pods) != 0 {
			t.Errorf("got %+v, want no pods and no problem", u)
		}

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("collect returned %v, want context.Canceled", err)
		}
	})
}

func TestCollectStopsWhenNobodyListens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		changes, done := make(chan change), make(chan error, 1)
		go func() { done <- collect(ctx, changes, make(chan PodUpdate)) }()
		select {
		case changes <- change{kind: put, pod: Pod{Name: "a"}}:
		case err := <-done:
			t.Fatalf("collect stopped: %v", err)
		}
		time.Sleep(time.Second) // collect is now trying to send
		cancel()
		<-done // synctest fails the test if collect is stuck here
	})
}

func testPod(name, version string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: name, ResourceVersion: version}}
}

func TestFollowRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := fake.NewClientset()
		var lists atomic.Int32
		client.PrependReactor("list", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
			n := lists.Add(1)
			return true, &corev1.PodList{
				ListMeta: metav1.ListMeta{ResourceVersion: fmt.Sprint(n * 100)},
				Items:    []corev1.Pod{*testPod(fmt.Sprintf("list-%d", n), "1")},
			}, nil
		})
		watchers := make(chan *watch.FakeWatcher)
		versions := make(chan string, 10)
		client.PrependWatchReactor("pods", func(a ktesting.Action) (bool, watch.Interface, error) {
			versions <- a.(ktesting.WatchActionImpl).ListOptions.ResourceVersion
			w := <-watchers
			if w == nil {
				return true, nil, errors.New("network down")
			}
			return true, w, nil
		})

		ctx, cancel := context.WithCancel(t.Context())
		changes, stopped := make(chan change), make(chan struct{})
		go func() { (&Cluster{client: client}).follow(ctx, "", changes); close(stopped) }()

		expect := func(kind changeKind, pod string) {
			t.Helper()
			c := <-changes
			name := c.pod.Name
			if c.kind == replaceAll {
				name = c.pods[0].Name
			}
			if c.kind != kind || name != pod {
				t.Fatalf("got kind %d pod %q, want kind %d pod %q (err %v)", c.kind, name, kind, pod, c.err)
			}
		}
		expectVersion := func(want string) {
			t.Helper()
			if got := <-versions; got != want {
				t.Fatalf("watch started at version %q, want %q", got, want)
			}
		}

		expect(replaceAll, "list-1")
		expectVersion("100")
		w := watch.NewFake()
		watchers <- w
		expect(connected, "")
		go w.Add(testPod("new", "101"))
		expect(put, "new")
		go w.Delete(testPod("new", "102"))
		expect(remove, "new")

		// The server closes the watch: continue from the last version, no new list.
		w.Stop()
		expectVersion("102")

		// The network fails: report it, then continue from the same version.
		watchers <- nil
		expect(trouble, "")
		expectVersion("102")
		w = watch.NewFake()
		watchers <- w
		expect(connected, "")

		// The version is too old: list everything again.
		gone := apierrors.NewResourceExpired("too old").Status()
		go w.Error(&gone)
		expect(replaceAll, "list-2")
		expectVersion("200")
		watchers <- watch.NewFake()
		expect(connected, "")

		cancel()
		<-stopped
	})
}
