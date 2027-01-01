package kubernetes

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestSecurityOf(t *testing.T) {
	yes, no, root, normal := true, false, int64(0), int64(1000)
	safe := &corev1.SecurityContext{RunAsNonRoot: &yes}
	one := func(s *corev1.SecurityContext) corev1.PodSpec {
		return corev1.PodSpec{Containers: []corev1.Container{{SecurityContext: s}}}
	}
	with := func(change func(*corev1.PodSpec)) corev1.PodSpec {
		spec := one(safe)
		change(&spec)
		return spec
	}
	folder := corev1.Volume{Name: "logs", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/var/log"}}}

	for name, tt := range map[string]struct {
		spec corev1.PodSpec
		want Risk
	}{
		"nothing set":       {one(nil), MayBeRoot},
		"not root":          {one(safe), 0},
		"normal user":       {one(&corev1.SecurityContext{RunAsUser: &normal}), 0},
		"root":              {one(&corev1.SecurityContext{RunAsUser: &root}), Root},
		"privileged":        {one(&corev1.SecurityContext{Privileged: &yes, RunAsUser: &root}), Privileged | Root},
		"not privileged":    {one(&corev1.SecurityContext{Privileged: &no, RunAsUser: &normal}), 0},
		"strong right":      {one(&corev1.SecurityContext{RunAsNonRoot: &yes, Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"SYS_ADMIN"}}}), ExtraRights},
		"harmless right":    {one(&corev1.SecurityContext{RunAsNonRoot: &yes, Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"NET_BIND_SERVICE"}}}), 0},
		"host network":      {with(func(s *corev1.PodSpec) { s.HostNetwork = true }), HostNetwork},
		"host processes":    {with(func(s *corev1.PodSpec) { s.HostPID = true }), HostProcesses},
		"folder not opened": {with(func(s *corev1.PodSpec) { s.Volumes = []corev1.Volume{folder} }), 0},
		"folder opened": {with(func(s *corev1.PodSpec) {
			s.Volumes = []corev1.Volume{folder}
			s.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "logs"}}
		}), HostFiles},
		"privileged setup": {with(func(s *corev1.PodSpec) {
			s.InitContainers = []corev1.Container{{SecurityContext: &corev1.SecurityContext{Privileged: &yes}}}
		}), Privileged},
		"own users": {corev1.PodSpec{HostUsers: &no, Containers: make([]corev1.Container, 1)}, 0},
		"set for the whole pod": {corev1.PodSpec{SecurityContext: &corev1.PodSecurityContext{RunAsUser: &normal},
			Containers: make([]corev1.Container, 1)}, 0},
		"container goes before pod": {corev1.PodSpec{SecurityContext: &corev1.PodSecurityContext{RunAsUser: &normal},
			Containers: []corev1.Container{{SecurityContext: &corev1.SecurityContext{RunAsUser: &root}}}}, Root},
		"one certain, one not": {corev1.PodSpec{Containers: []corev1.Container{{}, {SecurityContext: &corev1.SecurityContext{RunAsUser: &root}}}}, Root},
	} {
		if got := securityOf(&corev1.Pod{Spec: tt.spec}); got != tt.want {
			t.Errorf("%s: got %b, want %b", name, got, tt.want)
		}
	}
	if all := NoMemoryLimit | NoHealthCheck | LatestImage | Root; all.Security() != Root {
		t.Errorf("Security kept %b, want only Root", all.Security())
	}
}
