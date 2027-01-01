package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

var checkupColumns = []string{"NAME", "KIND", "PODS", "WHAT CAN GO WRONG"}

// checkupRows are the workloads with settings that can cause trouble, the most first.
func (m Model) checkupRows() []deskRow {
	return m.riskRows(func(r kubernetes.Risk, kind string, pods int) ([]string, health, int) {
		words := riskWords(r, kind, pods)
		return words, warning, len(words)
	})
}

// riskRows makes one row for each workload that judge has words for, the highest
// weight first. Pods of one Deployment have the same settings, so they share a row.
func (m Model) riskRows(judge func(r kubernetes.Risk, kind string, pods int) (words []string, h health, weight int)) []deskRow {
	type workload struct {
		pod   kubernetes.Pod // the one that Enter opens
		pods  int
		risks kubernetes.Risk
	}
	var found []*workload
	byName := map[string]*workload{}
	for _, n := range m.namespaces {
		if m.desk.namespace != "" && m.desk.namespace != n.name {
			continue
		}
		for _, p := range m.pods[n.name] {
			if !counts(p) {
				continue
			}
			key := p.Namespace + "/" + workloadOf(p)
			w := byName[key]
			if w == nil {
				w = &workload{pod: p}
				byName[key] = w
				found = append(found, w)
			}
			w.pods++
			w.risks |= p.Risks
		}
	}

	type item struct {
		row    deskRow
		weight int
	}
	var items []item
	for _, w := range found {
		kind, name, _ := strings.Cut(workloadOf(w.pod), "/")
		words, h, weight := judge(w.risks, kind, w.pods)
		if len(words) == 0 {
			continue
		}
		row := m.podRow(w.pod)
		row.health = h
		row.row.Cells = []string{name, kind, fmt.Sprint(w.pods), strings.Join(words, ", ")}
		items = append(items, item{row, weight})
	}
	slices.SortStableFunc(items, func(a, b item) int {
		return cmp.Or(cmp.Compare(b.weight, a.weight), cmp.Compare(a.row.row.Namespace, b.row.row.Namespace),
			cmp.Compare(a.row.row.Cells[0], b.row.row.Cells[0]))
	})
	rows := make([]deskRow, len(items))
	for i := range items {
		rows[i] = items[i].row
	}
	return rows
}

// podRisks are the same words for one pod.
func (m Model) podRisks(p kubernetes.Pod) []string {
	if !counts(p) {
		return nil
	}
	pods := 0
	for _, other := range m.pods[p.Namespace] {
		if counts(other) && workloadOf(other) == workloadOf(p) {
			pods++
		}
	}
	kind, _, _ := strings.Cut(workloadOf(p), "/")
	return riskWords(p.Risks, kind, pods)
}

// counts is false for pods that are done or on their way out.
func counts(p kubernetes.Pod) bool {
	return !isFinished(p) && p.State != "Terminating" && p.State != "Evicted"
}

// workloadOf is what made the pod, or the pod itself if it was made by hand.
func workloadOf(p kubernetes.Pod) string { return cmp.Or(p.Owner, "Pod/"+p.Name) }

// riskWords says what the settings miss.
func riskWords(r kubernetes.Risk, kind string, pods int) []string {
	var words []string
	add := func(when bool, text string) {
		if when {
			words = append(words, text)
		}
	}
	add(r.Has(kubernetes.NoMemoryLimit), "no memory limit")
	add(r.Has(kubernetes.NoHealthCheck), "no health check")
	// Jobs, and pods that belong to a node, are meant to be alone.
	add(pods == 1 && kind != "Job" && kind != "DaemonSet" && kind != "Node", "only one copy")
	add(r.Has(kubernetes.LatestImage), "image without a fixed version")
	return words
}
