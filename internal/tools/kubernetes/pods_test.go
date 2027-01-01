package kubernetes

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
)

func TestListPods(t *testing.T) {
	pod := func(ns, name, image string, restarts int32) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Image: image}}},
			Status: corev1.PodStatus{
				Phase:             corev1.PodRunning,
				ContainerStatuses: []corev1.ContainerStatus{{RestartCount: restarts}},
			},
		}
	}
	cluster := &Cluster{client: fake.NewClientset(
		pod("shop", "checkout", "shop/checkout:1", 3),
		pod("shop", "orders-db", "postgres:16", 0),
		pod("other", "cache", "redis:8", 0),
	)}

	pods, err := cluster.ListPods(t.Context(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Pod{
		"checkout":  {Namespace: "shop", Name: "checkout", State: "Running", Ready: "0/1", Restarts: 3, Kind: classify.App, Image: "shop/checkout:1", Risks: NoMemoryLimit | NoHealthCheck | MayBeRoot},
		"orders-db": {Namespace: "shop", Name: "orders-db", State: "Running", Ready: "0/1", Kind: "postgres", Image: "postgres:16", Port: "5432?", Risks: NoMemoryLimit | NoHealthCheck | MayBeRoot},
	}
	if len(pods) != len(want) {
		t.Fatalf("got %d pods, want %d: %+v", len(pods), len(want), pods)
	}
	for _, got := range pods {
		if got != want[got.Name] {
			t.Errorf("got %+v, want %+v", got, want[got.Name])
		}
	}

	all, err := cluster.ListPods(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Errorf("all namespaces: got %d pods, want 3", len(all))
	}
}

func TestStateOf(t *testing.T) {
	waiting := func(reason string) corev1.ContainerStatus {
		return corev1.ContainerStatus{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}
	}
	ended := func(reason string, code int32) corev1.ContainerStatus {
		return corev1.ContainerStatus{State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: reason, ExitCode: code}}}
	}
	running := corev1.ContainerStatus{Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}
	now := metav1.NewTime(time.Now())

	tests := []struct {
		want string
		pod  corev1.Pod
	}{
		{"Running", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{running}}}},
		{"CrashLoopBackOff", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{waiting("CrashLoopBackOff")}}}},
		{"Completed", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{ended("Completed", 0)}}}},
		{"NotReady", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{running, ended("Completed", 0)}}}},
		{"ExitCode:2", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{ended("", 2)}}}},
		{"Evicted", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}}},
		{"Terminating", corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}},
		{"Init:0/2", corev1.Pod{
			Spec:   corev1.PodSpec{InitContainers: make([]corev1.Container, 2)},
			Status: corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{{}, {}}},
		}},
		{"Init:ImagePullBackOff", corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{waiting("ImagePullBackOff")}}}},
	}
	for _, tt := range tests {
		if got := stateOf(&tt.pod); got != tt.want {
			t.Errorf("stateOf = %q, want %q", got, tt.want)
		}
	}
}
