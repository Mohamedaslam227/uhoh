package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// The first page is a map: one tile for each namespace, one block for each pod.
const (
	minTileWidth  = 28
	tileFrame     = 4 // the highlight bar, a space, and a gap of 2 after the tile
	maxBlockLines = 3 // bigger namespaces end in "+N"
)

// columns is how many tiles fit side by side.
func (m Model) columns() int {
	return max(1, m.width/minTileWidth)
}

func (m Model) tileWidth() int {
	return max(tileFrame+1, m.width/m.columns())
}

// tileRowHeight is how many lines a row of tiles needs: names, blocks and a gap.
func (m Model) tileRowHeight(tileRow int) int {
	perLine, blockLines := m.tileWidth()-tileFrame, 1
	first := tileRow * m.columns()
	for i := first; i < min(first+m.columns(), len(m.shownNamespaces)); i++ {
		blockLines = max(blockLines, (m.shownNamespaces[i].pods+perLine-1)/perLine)
	}
	return 1 + min(blockLines, maxBlockLines) + 1
}

// moveToTile highlights a tile and scrolls just enough to show it. On the map,
// list.top is a row of tiles.
func (m *Model) moveToTile(i int) {
	l := &m.namespaceList
	l.cursor = max(0, min(i, len(m.shownNamespaces)-1))
	tileRow := l.cursor / m.columns()
	l.top = min(l.top, tileRow)

	used := 0
	for r := tileRow; r >= l.top; r-- {
		used += m.tileRowHeight(r)
		if used-1 > m.rows() && r < tileRow { // the last gap may be cut off
			l.top = r + 1
			break
		}
	}
}

// moveByTileRow moves straight up or down on the map.
func (m *Model) moveByTileRow(rows int) {
	columns, last := m.columns(), len(m.shownNamespaces)-1
	column := m.namespaceList.cursor % columns
	tileRow := m.namespaceList.cursor/columns + rows
	tileRow = max(0, min(tileRow, max(0, last)/columns))
	m.moveToTile(tileRow*columns + column) // a short last row ends at its last tile
}

func (m Model) drawMap() []string {
	columns := m.columns()
	var lines []string
	for r := m.namespaceList.top; r*columns < len(m.shownNamespaces) && len(lines) < m.rows(); r++ {
		height := m.tileRowHeight(r)
		row := make([]string, height)
		for i := r * columns; i < min((r+1)*columns, len(m.shownNamespaces)); i++ {
			for j, line := range m.drawTile(m.shownNamespaces[i], i == m.namespaceList.cursor, height-1) {
				row[j] += line
			}
		}
		lines = append(lines, row...)
	}
	return lines[:min(len(lines), m.rows())]
}

func (m Model) drawTile(n namespace, isSelected bool, height int) []string {
	width := m.tileWidth() - tileFrame
	count := fmt.Sprint(" ", n.pods)
	name := cut(n.name, width-len(count))

	lines := []string{m.row(width+2, isSelected, []cell{{m.theme.strong, name}, {m.theme.muted, count}})}
	pods := m.pods[n.name]
	for i := 1; i < height; i++ {
		var cells []cell
		if len(pods) > width && i == maxBlockLines {
			// The text takes space from the blocks, which hides more pods.
			more, room := "", width
			for len(more)+room > width || more == "" {
				more = fmt.Sprintf(" +%d", len(pods)-room)
				room = min(room, max(0, width-len(more)))
				more = fmt.Sprintf(" +%d", len(pods)-room)
				if room == 0 {
					break
				}
			}
			cells = append(m.blocks(pods[:room], -1), cell{m.theme.muted, more})
			pods = nil
		} else {
			n := min(width, len(pods))
			cells = m.blocks(pods[:n], -1)
			pods = pods[n:]
		}
		lines = append(lines, m.row(width+2, isSelected, cells))
	}
	for i := range lines {
		lines[i] += "  "
	}
	return lines
}

// blocks draws one character for each pod. Neighbours with the same look share
// one piece, so a big map stays quick to draw. The marked pod is highlighted.
func (m Model) blocks(pods []kubernetes.Pod, marked int) []cell {
	var cells []cell
	previous := ""
	for i, p := range pods {
		symbol, style := block(p), m.blockStyle(p)
		if i == marked {
			cells = append(cells, cell{style.Reverse(true), symbol})
			previous = ""
			continue
		}
		if symbol == previous {
			cells[len(cells)-1].text += symbol
			continue
		}
		cells = append(cells, cell{style, symbol})
		previous = symbol
	}
	return cells
}

// block has a different shape for each state, so the map works without colour.
func block(p kubernetes.Pod) string {
	if isFinished(p) {
		return "□"
	}
	return [...]string{"✗", "▲", "◌", "■"}[healthOf(p)]
}

func (m Model) blockStyle(p kubernetes.Pod) lipgloss.Style {
	if isFinished(p) {
		return m.theme.muted
	}
	return m.theme.health[healthOf(p)]
}

func (m Model) legend() string {
	t := m.theme
	var parts []string
	for _, c := range []struct {
		style      lipgloss.Style
		sign, word string
	}{
		{t.health[healthy], "■", "running"}, {t.health[broken], "✗", "failing"}, {t.health[warning], "▲", "not ready"},
		{t.health[changing], "◌", "changing"}, {t.muted, "□", "finished"},
	} {
		parts = append(parts, c.style.Render(c.sign)+" "+t.muted.Render(c.word))
	}
	return "  " + strings.Join(parts, "   ")
}

// strip is the open namespace on one line, with the current pod marked.
func (m Model) strip() string {
	width := m.width - 4
	if width < 1 || len(m.shownPods) == 0 {
		return ""
	}
	// Too many pods for one line: show the part around the current one.
	start := max(0, min(m.podList.cursor-width/2, len(m.shownPods)-width))
	end := min(len(m.shownPods), start+width)
	line := "  "
	for _, c := range m.blocks(m.shownPods[start:end], m.podList.cursor-start) {
		line += c.style.Render(c.text)
	}
	return line
}

// drawMapLayout draws the whole screen: a map of namespaces, their pods, or one pod.
func (m Model) drawMapLayout() string {
	above := m.strip()
	if m.page == namespacesPage {
		above = m.legend()
	}
	if len(m.namespaces) == 0 {
		above = ""
	}
	lines := []string{m.headline(false), m.pathLine(), above, ""}

	content := m.content()
	for i := range m.rows() {
		line := ""
		if i < len(content) {
			line = content[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, m.focusLine(), m.commandLine(), m.keysLine())

	// A very small window can't show everything, so the main part shrinks last.
	lines = lines[:min(len(lines), m.height)]
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	return strings.Join(lines, "\n")
}

// mapKey decides what each key does on the map.
func (m Model) mapKey(key string) (tea.Model, tea.Cmd) {
	l, count := m.current()
	if m.page == namespacesPage && m.handleMapKey(key) {
		return m, nil
	}
	switch key {
	case "q":
		return m, tea.Quit
	case "enter":
		if p, ok := m.selectedPod(); ok && m.page == podsPage && opensData(p) {
			return m, m.openData(p.Namespace, p.Name)
		}
		m.open()
	case "p":
		if m.page == podsPage {
			m.open()
		}
	case "d":
		if m.page == podPage && m.opened.Kind != classify.App {
			return m, m.openData(m.opened.Namespace, m.opened.Name)
		}
	case "esc":
		m.back()
	case "/":
		if m.page != podPage {
			m.finding = true
		}
	case "l":
		return m, m.openPodLogs()
	case "n":
		m.nextProblem(1)
	case "N":
		m.nextProblem(-1)
	case "up", "k":
		m.moveTo(l.cursor - 1)
	case "down", "j":
		m.moveTo(l.cursor + 1)
	case "pgup":
		m.moveTo(l.cursor - m.podRows())
	case "pgdown":
		m.moveTo(l.cursor + m.podRows())
	case "home", "g":
		m.moveTo(0)
	case "end", "G":
		m.moveTo(count - 1)
	case "ctrl+r":
		if m.watching {
			return m, nil // already live
		}
		m.loading = true
		return m, m.load()
	}
	return m, nil
}

// handleMapKey handles the keys that move differently on the map, where you can
// also go left and right.
func (m *Model) handleMapKey(key string) bool {
	switch key {
	case "left", "h":
		m.moveToTile(m.namespaceList.cursor - 1)
	case "right", "l":
		m.moveToTile(m.namespaceList.cursor + 1)
	case "up", "k":
		m.moveByTileRow(-1)
	case "down", "j":
		m.moveByTileRow(1)
	case "pgup":
		m.moveByTileRow(-max(1, m.rows()/m.tileRowHeight(0)))
	case "pgdown":
		m.moveByTileRow(max(1, m.rows()/m.tileRowHeight(0)))
	default:
		return false
	}
	return true
}

// moveOnMap puts the cursor on a row. On a pod's own page, it opens that pod, so
// you can go pod by pod without returning to the list.
func (m *Model) moveOnMap(row int) {
	if m.page == namespacesPage {
		m.moveToTile(row)
		return
	}
	m.podList.moveTo(row, len(m.shownPods), m.podRows())
	if p, ok := m.selectedPod(); ok && m.page == podPage {
		m.opened, m.gone = p, false
	}
}

// open goes one level deeper: namespaces → pods → one pod.
func (m *Model) open() {
	switch m.page {
	case namespacesPage:
		n, ok := m.selectedNamespace()
		if !ok {
			return
		}
		m.page, m.namespace, m.podList = podsPage, n.name, list{}
	case podsPage:
		p, ok := m.selectedPod()
		if !ok {
			return
		}
		m.page, m.opened = podPage, p
	}
	m.stopFinding()
}

// back goes one level up.
func (m *Model) back() {
	switch {
	case m.page == podPage:
		m.page = podsPage
	case m.page == podsPage && m.opts.Namespace == "":
		m.page = namespacesPage
	}
	m.refresh()
}

// mapKeys lists the keys of the map.
func (m Model) mapKeys(problem [2]string) [][2]string {
	var keys [][2]string
	switch {
	case m.page == namespacesPage:
		keys = [][2]string{{"↑↓←→", "move"}, {"enter", "open"}, {"/", "find"}, problem, {"c", "clusters"}, {"t", "workspace"}, {"q", "quit"}}
	case m.page == podsPage:
		keys = [][2]string{{"↑↓", "move"}, {"enter", "open"}, {"l", "logs"}, {"/", "find"}, problem}
		if p, ok := m.selectedPod(); ok && opensData(p) {
			keys = append([][2]string{{"↑↓", "move"}, {"enter", "open " + string(p.Kind)}, {"p", "pod"}}, keys[2:]...)
		}
		if m.opts.Namespace == "" {
			keys = append(keys, [2]string{"esc", "map"})
		}
		keys = append(keys, [2]string{"a", "actions"}, [2]string{"q", "quit"})
	default:
		keys = [][2]string{{"↑↓", "previous/next pod"}, {"l", "logs"}, problem, {"esc", "pods"}, {"q", "quit"}}
		if m.opened.Kind != classify.App {
			keys = append([][2]string{{"d", "open " + string(m.opened.Kind)}}, keys...)
		}
	}
	if !m.watching {
		keys = append(keys, [2]string{"ctrl+r", "refresh"})
	}
	return keys
}

// mapCommand is the kubectl command that shows the same.
func (m Model) mapCommand() string {
	var command string
	switch m.page {
	case namespacesPage:
		command = "kubectl get pods -A"
	case podsPage:
		command = "kubectl get pods -n " + m.namespace
	case podPage:
		command = "kubectl describe pod " + m.opened.Name + " -n " + m.namespace
	}
	if m.opts.Context != "" {
		command += " --context " + m.opts.Context
	}
	return command
}

// chosenOnMap is what the cursor is on.
func (m Model) chosenOnMap() (target, bool) {
	p := m.opened
	if m.page == podsPage {
		p, _ = m.selectedPod()
	}
	return target{kubernetes.Pods, p.Namespace, p.Name}, m.page != namespacesPage && p.Name != ""
}
