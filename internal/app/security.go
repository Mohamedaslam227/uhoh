package app

import "github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"

var securityColumns = []string{"NAME", "KIND", "PODS", "WHAT IT MAY DO"}

// securityRows are the workloads that could harm more than themselves after a
// break-in, the most dangerous first.
func (m Model) securityRows() []deskRow {
	return m.riskRows(func(r kubernetes.Risk, _ string, _ int) ([]string, health, int) {
		h := warning
		if r.Security() == kubernetes.MayBeRoot {
			h = healthy // very common, and perhaps not even true
		}
		return securityWords(r), h, int(r.Security())
	})
}

// securityWords says what the settings allow, the most dangerous first.
func securityWords(r kubernetes.Risk) []string {
	var words []string
	for _, known := range []struct {
		risk kubernetes.Risk
		text string
	}{
		{kubernetes.Privileged, "full control of its node"},
		{kubernetes.ExtraRights, "strong system rights"},
		{kubernetes.HostProcesses, "sees the node's processes"},
		{kubernetes.HostFiles, "opens the node's files"},
		{kubernetes.HostNetwork, "uses the node's network"},
		{kubernetes.Root, "runs as root"},
		{kubernetes.MayBeRoot, "may run as root"},
	} {
		if r.Has(known.risk) {
			words = append(words, known.text)
		}
	}
	return words
}
