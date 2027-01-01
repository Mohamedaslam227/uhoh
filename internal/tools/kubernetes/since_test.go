package kubernetes

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNotReadySince(t *testing.T) {
	at := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	pod := func(ready corev1.ConditionStatus, restarts int32) *corev1.Pod {
		return &corev1.Pod{Status: corev1.PodStatus{
			Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: ready, LastTransitionTime: metav1.NewTime(at)}},
			ContainerStatuses: []corev1.ContainerStatus{{RestartCount: restarts}},
		}}
	}
	for name, tt := range map[string]struct {
		pod  *corev1.Pod
		want time.Time
	}{
		"ready":      {pod(corev1.ConditionTrue, 0), time.Time{}},
		"not ready":  {pod(corev1.ConditionFalse, 0), at},
		"restarting": {pod(corev1.ConditionFalse, 3), time.Time{}},
		"no status":  {&corev1.Pod{}, time.Time{}},
	} {
		if got := notReadySince(tt.pod); !got.Equal(tt.want) {
			t.Errorf("%s: got %v, want %v", name, got, tt.want)
		}
	}
}
