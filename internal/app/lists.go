package app

import (
	"cmp"
	"slices"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// list is a place in a list: the highlighted row and the first row on screen.
type list struct {
	cursor, top int
}

// moveTo highlights a row, without going past either end, and scrolls just
// enough to show it.
func (l *list) moveTo(row, count, height int) {
	l.cursor = max(0, min(row, count-1))
	l.top = min(l.top, l.cursor)
	l.top = max(l.top, l.cursor-height+1)
	l.top = max(0, min(l.top, count-height))
}

// namespace is one tile on the map.
type namespace struct {
	name                            string
	pods, broken, warning, changing int
}

// health is the worst problem inside. A normal deploy doesn't count, so
// namespaces don't jump around while pods are being replaced.
func (n namespace) health() health {
	switch {
	case n.broken > 0:
		return broken
	case n.warning > 0:
		return warning
	default:
		return healthy
	}
}

// group sorts new pods into their namespaces.
func (m *Model) group(pods []kubernetes.Pod) {
	m.pods = map[string][]kubernetes.Pod{}
	for _, p := range pods {
		m.pods[p.Namespace] = append(m.pods[p.Namespace], p)
	}

	m.namespaces, m.total = nil, namespace{}
	for name, pods := range m.pods {
		n := namespace{name: name, pods: len(pods)}
		for _, p := range pods {
			switch healthOf(p) {
			case broken:
				n.broken++
			case warning:
				n.warning++
			case changing:
				n.changing++
			}
		}
		m.namespaces = append(m.namespaces, n)
		m.total.pods += n.pods
		m.total.broken += n.broken
		m.total.warning += n.warning
		m.total.changing += n.changing
		slices.SortFunc(pods, func(a, b kubernetes.Pod) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name))
		})
	}
	slices.SortFunc(m.namespaces, func(a, b namespace) int {
		return cmp.Or(cmp.Compare(a.health(), b.health()), cmp.Compare(a.name, b.name))
	})
}

// rank orders pods: problems first, finished jobs last.
func rank(p kubernetes.Pod) int {
	if isFinished(p) {
		return int(healthy) + 1
	}
	return int(healthOf(p))
}

// refresh works out what the lists show after anything changed. The cursor
// stays on the same item, not on the same row.
func (m *Model) refresh() {
	m.rebuildRows()
	oldNamespace, _ := m.selectedNamespace()
	oldPod, _ := m.selectedPod()

	namespaceQuery, podQuery := "", ""
	if m.page == namespacesPage {
		namespaceQuery = m.query
	} else {
		podQuery = m.query
	}
	m.shownNamespaces = filter(m.namespaces, namespaceQuery, func(n namespace) string { return n.name })
	m.shownPods = filter(m.pods[m.namespace], podQuery, func(p kubernetes.Pod) string { return p.Name })

	row := slices.IndexFunc(m.shownNamespaces, func(n namespace) bool { return n.name == oldNamespace.name })
	if row < 0 {
		row = m.namespaceList.cursor
	}
	m.moveToTile(row)

	row = slices.IndexFunc(m.shownPods, func(p kubernetes.Pod) bool { return p.Name == oldPod.Name })
	if row < 0 {
		row = m.podList.cursor
	}
	m.podList.moveTo(row, len(m.shownPods), m.podRows())

	if m.page == podPage {
		i := slices.IndexFunc(m.shownPods, func(p kubernetes.Pod) bool { return p.Name == m.opened.Name })
		m.gone = i < 0
		if i >= 0 {
			m.opened = m.shownPods[i]
		}
	}
}

// selectedNamespace returns the highlighted namespace. The bool is false when
// the list is empty.
func (m Model) selectedNamespace() (namespace, bool) {
	if m.namespaceList.cursor >= len(m.shownNamespaces) {
		return namespace{}, false
	}
	return m.shownNamespaces[m.namespaceList.cursor], true
}

func (m Model) selectedPod() (kubernetes.Pod, bool) {
	if m.podList.cursor >= len(m.shownPods) {
		return kubernetes.Pod{}, false
	}
	return m.shownPods[m.podList.cursor], true
}

// current returns the list you are moving through, and how many items it has.
func (m *Model) current() (*list, int) {
	if m.page == namespacesPage {
		return &m.namespaceList, len(m.shownNamespaces)
	}
	return &m.podList, len(m.shownPods)
}

// rows is the space for the main part: everything except 4 lines above and 3 below.
func (m Model) rows() int {
	return max(1, m.height-7)
}

// podRows is how many pods fit. The highlighted pod unfolds, which takes space.
func (m Model) podRows() int {
	return max(1, m.rows()-unfoldedLines)
}
