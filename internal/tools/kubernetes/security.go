package kubernetes

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
)

// strongRights are the Linux capabilities that let a container take over its node, or
// come close to it.
var strongRights = []corev1.Capability{"ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_PTRACE", "SYS_RAWIO", "BPF", "DAC_READ_SEARCH"}

// securityOf finds settings that make a break-in worse. It can't see what the image
// itself does, so it says "may be root" when only the image knows.
func securityOf(pod *corev1.Pod) Risk {
	var found Risk
	if pod.Spec.HostNetwork {
		found |= HostNetwork
	}
	if pod.Spec.HostPID || pod.Spec.HostIPC {
		found |= HostProcesses
	}

	hostFolders := map[string]bool{}
	for _, v := range pod.Spec.Volumes {
		hostFolders[v.Name] = v.HostPath != nil
	}
	// Setup containers run only for a moment, but that is enough to do harm.
	for _, c := range slices.Concat(pod.Spec.InitContainers, pod.Spec.Containers) {
		for _, mount := range c.VolumeMounts {
			if hostFolders[mount.Name] {
				found |= HostFiles
			}
		}
		if c.SecurityContext == nil {
			continue
		}
		if c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged {
			found |= Privileged
		}
		if rights := c.SecurityContext.Capabilities; rights != nil {
			if slices.ContainsFunc(rights.Add, func(r corev1.Capability) bool { return slices.Contains(strongRights, r) }) {
				found |= ExtraRights
			}
		}
	}

	for _, c := range pod.Spec.Containers {
		found |= rootRisk(pod, c)
	}
	if found.Has(Root) {
		found &^= MayBeRoot // the certain one says enough
	}
	return found
}

// rootRisk says if the main program can be root. What the container sets goes before
// what the pod sets.
func rootRisk(pod *corev1.Pod, c corev1.Container) Risk {
	if pod.Spec.OS != nil && pod.Spec.OS.Name == corev1.Windows {
		return 0 // it has no root
	}
	if pod.Spec.HostUsers != nil && !*pod.Spec.HostUsers {
		return 0 // root in this pod is a normal user on the node
	}
	var user *int64
	var forbidden *bool
	if s := pod.Spec.SecurityContext; s != nil {
		user, forbidden = s.RunAsUser, s.RunAsNonRoot
	}
	if s := c.SecurityContext; s != nil {
		if s.RunAsUser != nil {
			user = s.RunAsUser
		}
		if s.RunAsNonRoot != nil {
			forbidden = s.RunAsNonRoot
		}
	}
	switch {
	case forbidden != nil && *forbidden:
		return 0 // Kubernetes refuses to start it as root
	case user == nil:
		return MayBeRoot
	case *user == 0:
		return Root
	}
	return 0
}
