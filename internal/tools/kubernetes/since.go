package kubernetes

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// VersionLabel is on the rows of Changes that are a version of a Deployment. Its value
// is the name of the ReplicaSet, the same as Version of a pod.
const VersionLabel = "replicaset"

func versionOf(pod *corev1.Pod) string {
	if owner := metav1.GetControllerOf(pod); owner != nil && owner.Kind == "ReplicaSet" {
		return owner.Name
	}
	return ""
}

// notReadySince is when the trouble of a pod began. A pod that restarts becomes ready
// and not ready again and again, and only the last time is kept. So then we can't tell.
func notReadySince(pod *corev1.Pod) time.Time {
	if restartsOf(pod) > 0 {
		return time.Time{}
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status != corev1.ConditionTrue {
			return c.LastTransitionTime.Time
		}
	}
	return time.Time{}
}
