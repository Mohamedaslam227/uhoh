package kubernetes

import corev1 "k8s.io/api/core/v1"

// promisedTo is what Kubernetes counts for a pod when it looks for room on a node. That
// is more than the sum of its main containers, and it ignores what the pod really uses.
func promisedTo(pod *corev1.Pod) Amount {
	if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return Amount{} // it is done, so others may have the room
	}
	var total Amount
	for _, c := range pod.Spec.Containers {
		total = total.plus(amount(c.Resources.Requests))
	}
	// Setup containers run one after the other, next to the sidecars that started before.
	sidecars := sidecarsOf(pod)
	var beside, most Amount
	for _, c := range pod.Spec.InitContainers {
		asks := amount(c.Resources.Requests)
		if sidecars[c.Name] {
			total, beside = total.plus(asks), beside.plus(asks)
			most = most.atLeast(beside)
		} else {
			most = most.atLeast(beside.plus(asks))
		}
	}
	total = total.atLeast(most)
	if r := pod.Spec.Resources; r != nil { // set for the whole pod, which goes first
		whole := amount(r.Requests)
		if _, ok := r.Requests[corev1.ResourceCPU]; ok {
			total.CPU = whole.CPU
		}
		if _, ok := r.Requests[corev1.ResourceMemory]; ok {
			total.Memory = whole.Memory
		}
	}
	return total.plus(amount(pod.Spec.Overhead))
}

func (a Amount) plus(b Amount) Amount { return Amount{a.CPU + b.CPU, a.Memory + b.Memory} }

func (a Amount) atLeast(b Amount) Amount { return Amount{max(a.CPU, b.CPU), max(a.Memory, b.Memory)} }
