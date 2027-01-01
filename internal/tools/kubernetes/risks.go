package kubernetes

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Risk is something in a pod's settings that can cause trouble later. One number
// holds several, so pods can still be compared with ==.
type Risk uint

const (
	NoMemoryLimit Risk = 1 << iota
	NoHealthCheck
	LatestImage

	// About security, the least dangerous first, so a bigger number is worse.
	MayBeRoot     // nothing forbids it, so the image decides
	Root          // the settings ask for it
	HostNetwork   // it uses the network of the node
	HostFiles     // it opens a folder of the node
	HostProcesses // it sees the processes of the node
	ExtraRights   // Linux rights that are close to full control
	Privileged    // full control of the node
)

// Security keeps only the risks about security.
func (r Risk) Security() Risk { return r &^ (MayBeRoot - 1) }

func (r Risk) Has(one Risk) bool { return r&one != 0 }

// risksOf looks only at the settings, so it also works for a pod that runs well.
func risksOf(pod *corev1.Pod) Risk {
	found := securityOf(pod)
	wholePod := pod.Spec.Resources != nil && !pod.Spec.Resources.Limits.Memory().IsZero()
	ownerKind, _, _ := strings.Cut(workloadOf(pod), "/")
	for _, c := range pod.Spec.Containers {
		if !wholePod && c.Resources.Limits.Memory().IsZero() {
			found |= NoMemoryLimit
		}
		// A Job is done when it ends, so it needs no check.
		if ownerKind != "Job" && c.ReadinessProbe == nil && c.LivenessProbe == nil && c.StartupProbe == nil {
			found |= NoHealthCheck
		}
		if isLatest(c.Image) {
			found |= LatestImage
		}
	}
	return found
}

// isLatest says if the image can be a different one tomorrow. Without a version,
// Kubernetes uses "latest" too.
func isLatest(image string) bool {
	if image == "" || strings.Contains(image, "@") { // a digest never changes
		return false
	}
	name := image[strings.LastIndex(image, "/")+1:] // the registry can have a port
	_, version, _ := strings.Cut(name, ":")
	return version == "" || version == "latest"
}

// workloadOf says what made the pod, such as "Deployment/checkout", or "" for a pod that
// was made by hand.
func workloadOf(pod *corev1.Pod) string {
	owner := metav1.GetControllerOf(pod)
	if owner == nil {
		return ""
	}
	// A Deployment makes a new ReplicaSet for each version, with this label in its name.
	if hash := pod.Labels["pod-template-hash"]; owner.Kind == "ReplicaSet" && hash != "" {
		if name, ok := strings.CutSuffix(owner.Name, "-"+hash); ok {
			return "Deployment/" + name
		}
	}
	return owner.Kind + "/" + owner.Name
}
