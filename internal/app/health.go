package app

import (
	"strings"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

type health int

// In order of urgency, so sorting puts problems first.
const (
	broken health = iota
	warning
	changing
	healthy
)

func healthOf(p kubernetes.Pod) health {
	switch p.State {
	case "Running":
		ready, total, _ := strings.Cut(p.Ready, "/")
		if ready != total {
			return warning // running, but not ready for traffic
		}
		return healthy
	case "Completed", "Succeeded":
		return healthy
	case "Pending", "ContainerCreating", "PodInitializing", "Terminating":
		return changing
	case "NotReady", "Unknown", "ContainerStatusUnknown":
		return warning
	}
	// "Init:1/3" is progress, but "Init:Error" is a problem.
	if step, ok := strings.CutPrefix(p.State, "Init:"); ok && strings.Contains(step, "/") {
		return changing
	}
	return broken
}

func (h health) symbol() string {
	return [...]string{"✗", "!", "◌", "●"}[h]
}
