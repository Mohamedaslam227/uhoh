package kubernetes

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRisksOf(t *testing.T) {
	limits := corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")}}
	good := corev1.Container{Image: "shop/web:1", Resources: limits, LivenessProbe: &corev1.Probe{}}
	bare := corev1.Container{Image: "shop/web"}
	yes := true
	job := metav1.ObjectMeta{OwnerReferences: []metav1.OwnerReference{{Kind: "Job", Name: "backup", Controller: &yes}}}

	for name, tt := range map[string]struct {
		pod  corev1.Pod
		want Risk
	}{
		"good":                {corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{good}}}, 0},
		"bare":                {corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{bare}}}, NoMemoryLimit | NoHealthCheck | LatestImage},
		"one of two":          {corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{good, bare}}}, NoMemoryLimit | NoHealthCheck | LatestImage},
		"limit for whole pod": {corev1.Pod{Spec: corev1.PodSpec{Resources: &limits, Containers: []corev1.Container{bare}}}, NoHealthCheck | LatestImage},
		"job":                 {corev1.Pod{ObjectMeta: job, Spec: corev1.PodSpec{Containers: []corev1.Container{bare}}}, NoMemoryLimit | LatestImage},
	} {
		if got := risksOf(&tt.pod) &^ MayBeRoot; got != tt.want {
			t.Errorf("%s: got %b, want %b", name, got, tt.want)
		}
	}
}

func TestIsLatest(t *testing.T) {
	for image, want := range map[string]bool{
		"web": true, "web:latest": true, "registry:5000/web": true, "registry:5000/web:latest": true,
		"web:1.2": false, "registry:5000/web:1.2": false, "web@sha256:abc": false, "web:latest@sha256:abc": false, "": false,
	} {
		if got := isLatest(image); got != want {
			t.Errorf("isLatest(%q) = %v, want %v", image, got, want)
		}
	}
}

func TestWorkloadOf(t *testing.T) {
	yes := true
	owned := func(kind, name, hash string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Labels:          map[string]string{"pod-template-hash": hash},
			OwnerReferences: []metav1.OwnerReference{{Kind: kind, Name: name, Controller: &yes}},
		}}
	}
	for _, tt := range []struct {
		pod  *corev1.Pod
		want string
	}{
		{&corev1.Pod{}, ""},
		{owned("ReplicaSet", "web-7c9fd", "7c9fd"), "Deployment/web"},
		{owned("ReplicaSet", "by-hand", ""), "ReplicaSet/by-hand"},
		{owned("StatefulSet", "db", ""), "StatefulSet/db"},
	} {
		if got := workloadOf(tt.pod); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
