package kubernetes

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestPromisedTo(t *testing.T) {
	list := func(cpu string) corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse("1Mi")}
	}
	asks := func(name, cpu string) corev1.Container {
		return corev1.Container{Name: name, Resources: corev1.ResourceRequirements{Requests: list(cpu)}}
	}
	always := corev1.ContainerRestartPolicyAlways
	sidecar := asks("proxy", "50m")
	sidecar.RestartPolicy = &always
	main := []corev1.Container{asks("a", "100m"), asks("b", "200m")}

	for name, tt := range map[string]struct {
		pod  corev1.Pod
		want Amount
	}{
		"two containers":    {corev1.Pod{Spec: corev1.PodSpec{Containers: main}}, Amount{300, 2 << 20}},
		"small setup":       {corev1.Pod{Spec: corev1.PodSpec{Containers: main, InitContainers: []corev1.Container{asks("i", "100m")}}}, Amount{300, 2 << 20}},
		"big setup":         {corev1.Pod{Spec: corev1.PodSpec{Containers: main, InitContainers: []corev1.Container{asks("i", "900m")}}}, Amount{900, 2 << 20}},
		"sidecar":           {corev1.Pod{Spec: corev1.PodSpec{Containers: main, InitContainers: []corev1.Container{sidecar}}}, Amount{350, 3 << 20}},
		"setup and sidecar": {corev1.Pod{Spec: corev1.PodSpec{Containers: main, InitContainers: []corev1.Container{sidecar, asks("i", "900m")}}}, Amount{950, 3 << 20}},
		"whole pod":         {corev1.Pod{Spec: corev1.PodSpec{Containers: main, Resources: &corev1.ResourceRequirements{Requests: list("1")}}}, Amount{1000, 1 << 20}},
		"overhead":          {corev1.Pod{Spec: corev1.PodSpec{Containers: main, Overhead: list("10m")}}, Amount{310, 3 << 20}},
		"finished":          {corev1.Pod{Spec: corev1.PodSpec{Containers: main}, Status: corev1.PodStatus{Phase: corev1.PodSucceeded}}, Amount{}},
		"evicted":           {corev1.Pod{Spec: corev1.PodSpec{Containers: main}, Status: corev1.PodStatus{Phase: corev1.PodFailed}}, Amount{}},
	} {
		if got := promisedTo(&tt.pod); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tt.want)
		}
	}
}
