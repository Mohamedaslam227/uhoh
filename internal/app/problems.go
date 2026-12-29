package app

import "github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"

// problems returns every pod that needs attention, the worst first.
func (m Model) problems(namespace string) []kubernetes.Pod {
	var problems []kubernetes.Pod
	for _, n := range m.namespaces {
		for _, p := range m.pods[n.name] {
			if healthOf(p) <= warning && (namespace == "" || namespace == n.name) {
				problems = append(problems, p)
			}
		}
	}
	return problems
}

// nextProblem jumps to the next pod that needs attention, in any namespace.
// Direction -1 goes to the previous one. After the last, it starts again.
func (m *Model) nextProblem(direction int) {
	problems := m.problems("")
	if len(problems) == 0 {
		return
	}

	// Where are we now? From the map, start at the first or the last problem.
	at := -1
	if direction < 0 {
		at = 0
	}
	if current, ok := m.selectedPod(); ok && m.page != namespacesPage {
		for i, p := range problems {
			if p.Namespace == current.Namespace && p.Name == current.Name {
				at = i
			}
		}
	}
	next := problems[(at+direction+len(problems))%len(problems)]

	if m.page == namespacesPage {
		m.page = podsPage
	}
	m.finding, m.query = false, ""
	if m.namespace != next.Namespace {
		m.namespace, m.podList = next.Namespace, list{}
	}
	m.opened = next
	m.refresh()
	for i, p := range m.shownPods {
		if p.Name == next.Name {
			m.moveTo(i)
		}
	}
	// Esc should return to this namespace on the map.
	for i, n := range m.shownNamespaces {
		if n.name == next.Namespace {
			m.moveToTile(i)
		}
	}
}
