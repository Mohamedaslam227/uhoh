package kubernetes

import (
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// kindOf says what a pod is. A pod can hold several containers, so the first
// one we recognise decides.
func kindOf(pod *corev1.Pod) classify.Kind {
	for _, c := range pod.Spec.Containers {
		if kind := containerKind(c); kind != classify.App {
			return kind
		}
	}
	return classify.App
}

func containerKind(c corev1.Container) classify.Kind {
	return classify.Container(c.Image, startCommand(c))
}

func portOf(pod *corev1.Pod) string {
	for _, c := range pod.Spec.Containers {
		if t, ok := tools.Named(containerKind(c)); ok {
			d := databaseIn(c, t)
			return PortText(d.Port, d.Source)
		}
	}
	return ""
}

func startCommand(c corev1.Container) string {
	return strings.Join(append(slices.Clone(c.Command), c.Args...), " ")
}

// imageOf returns the image that decided the pod's kind, or else the first one.
func imageOf(pod *corev1.Pod) string {
	for _, c := range pod.Spec.Containers {
		if containerKind(c) != classify.App {
			return c.Image
		}
	}
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	return pod.Spec.Containers[0].Image
}

// readyOf counts ready containers, such as "1/2". Sidecars count too.
func readyOf(pod *corev1.Pod) string {
	ready, total := 0, len(pod.Spec.Containers)
	for _, s := range pod.Status.ContainerStatuses {
		if s.Ready {
			ready++
		}
	}
	sidecars := sidecarsOf(pod)
	total += len(sidecars)
	for _, s := range pod.Status.InitContainerStatuses {
		if sidecars[s.Name] && s.Ready {
			ready++
		}
	}
	return fmt.Sprintf("%d/%d", ready, total)
}

// sidecarsOf names the init containers that keep running beside the main ones.
func sidecarsOf(pod *corev1.Pod) map[string]bool {
	sidecars := map[string]bool{}
	for _, c := range pod.Spec.InitContainers {
		if c.RestartPolicy != nil && *c.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			sidecars[c.Name] = true
		}
	}
	return sidecars
}

// restartsOf adds up the restarts of the pod's main containers.
func restartsOf(pod *corev1.Pod) int {
	total := 0
	for _, s := range pod.Status.ContainerStatuses {
		total += int(s.RestartCount)
	}
	return total
}

// stateOf gives the same word kubectl shows under STATUS. The pod's phase alone
// is not enough: a crashing pod still has the phase "Running".
func stateOf(pod *corev1.Pod) string {
	finished := pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
	if pod.DeletionTimestamp != nil && !finished {
		return "Terminating"
	}
	if state := initState(pod); state != "" {
		return state
	}

	state := string(pod.Status.Phase)
	if pod.Status.Reason != "" {
		state = pod.Status.Reason // for example "Evicted"
	}

	running := false
	// Backwards, so the first container has the final say, like kubectl.
	for i := len(pod.Status.ContainerStatuses) - 1; i >= 0; i-- {
		s := pod.Status.ContainerStatuses[i]
		switch {
		case s.State.Waiting != nil && s.State.Waiting.Reason != "":
			state = s.State.Waiting.Reason
		case s.State.Terminated != nil:
			state = exitReason(s.State.Terminated)
		case s.State.Running != nil && s.Ready:
			running = true
		}
	}

	// One container finished but another is still working.
	if state == "Completed" && running {
		if isReady(pod) {
			return "Running"
		}
		return "NotReady"
	}
	return state
}

// initState describes setup containers that have not finished, or returns "".
func initState(pod *corev1.Pod) string {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodInitialized && cond.Status == corev1.ConditionTrue {
			return ""
		}
	}

	sidecars := sidecarsOf(pod) // these keep running, so "started" is enough
	for i, s := range pod.Status.InitContainerStatuses {
		switch {
		case s.State.Terminated != nil && s.State.Terminated.ExitCode == 0:
			continue
		case sidecars[s.Name] && s.Started != nil && *s.Started:
			continue
		case s.State.Terminated != nil:
			return "Init:" + exitReason(s.State.Terminated)
		case s.State.Waiting != nil && s.State.Waiting.Reason != "" && s.State.Waiting.Reason != "PodInitializing":
			return "Init:" + s.State.Waiting.Reason
		default:
			return fmt.Sprintf("Init:%d/%d", i, len(pod.Spec.InitContainers))
		}
	}
	return ""
}

func exitReason(t *corev1.ContainerStateTerminated) string {
	switch {
	case t.Reason != "":
		return t.Reason
	case t.Signal != 0:
		return fmt.Sprintf("Signal:%d", t.Signal)
	default:
		return fmt.Sprintf("ExitCode:%d", t.ExitCode)
	}
}

func isReady(pod *corev1.Pod) bool {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}
