package app

import (
	"fmt"
	"strings"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// plain says what Kubernetes' own words mean. It never guesses the cause.
var plain = map[string]string{
	"CrashLoopBackOff":           "keeps crashing and restarting",
	"Error":                      "stopped with an error",
	"OOMKilled":                  "ran out of memory",
	"ImagePullBackOff":           "can't download its image",
	"ErrImagePull":               "can't download its image",
	"InvalidImageName":           "its image name is not valid",
	"CreateContainerConfigError": "has a problem in its settings",
	"CreateContainerError":       "could not create its container",
	"RunContainerError":          "could not start its container",
	"ContainerCannotRun":         "could not start its container",
	"DeadlineExceeded":           "ran too long and was stopped",
	"Evicted":                    "was pushed off its node",
	"ContainerStatusUnknown":     "Kubernetes lost track of it",
	"Unknown":                    "Kubernetes lost track of it",
	"NotReady":                   "not ready",
	"Pending":                    "waiting to start",
	"ContainerCreating":          "starting",
	"PodInitializing":            "starting",
	"Terminating":                "shutting down",
	"Completed":                  "finished",
	"Succeeded":                  "finished",
}

// describe says how a pod is doing in plain words.
func describe(p kubernetes.Pod) string {
	if p.State == "Running" {
		words := "running"
		if healthOf(p) != healthy {
			words = "running, but not ready"
		}
		switch p.Restarts {
		case 0:
			return words
		case 1:
			return words + ", restarted once"
		default:
			return fmt.Sprintf("%s, restarted %d times", words, p.Restarts)
		}
	}
	if step, ok := strings.CutPrefix(p.State, "Init:"); ok {
		if strings.Contains(step, "/") {
			return "setting up, " + step + " steps done"
		}
		if words, ok := plain[step]; ok {
			return "setup: " + words
		}
	}
	if words, ok := plain[p.State]; ok {
		return words
	}
	return p.State // no translation, so show the original
}

func isFinished(p kubernetes.Pod) bool {
	return p.State == "Completed" || p.State == "Succeeded"
}
