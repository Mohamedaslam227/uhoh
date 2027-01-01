package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// View draws the whole screen from the model.
func (m Model) View() tea.View {
	v := tea.NewView(m.draw())
	v.AltScreen = true // full screen, and your old terminal text returns on quit
	return v
}

// unfoldedLines is the space kept for the facts under the highlighted pod.
const unfoldedLines = 3

// draw puts the screen together: is anything wrong, where am I, the main part,
// and what can I do.
func (m Model) draw() string {
	if m.width < 4 || m.height == 0 {
		return "" // we don't know the size yet
	}

	if m.change != nil {
		return m.drawChange()
	}
	if m.logs != nil {
		return m.drawLogs()
	}
	if m.data != nil {
		return m.drawData()
	}
	if m.paper != nil {
		return m.drawPaper()
	}
	return m.layoutNow().draw(m)
}

// headline answers the first question: do I need to do something? With the logo in front, the name isn't needed again.
func (m Model) headline(logo bool) string {
	t, updated := m.theme, m.theme.muted.Render("updated "+m.loadedAt.Format("15:04:05"))
	noData := m.loadedAt.IsZero()

	badge, words := t.badgeGood.Render(" all good "), "nothing needs you"
	if s := m.total.summary(); s != "healthy" {
		words = s
	}
	if m.total.health() != healthy {
		badge = t.badgeBad.Render(" uhoh ")
	}

	var right string
	switch {
	case m.err != nil:
		badge = t.badgeBad.Render(" uhoh ")
		words = "can't reach the cluster"
		right = t.health[broken].Render("✗ not connected")
		if !noData {
			words = "lost the connection, this is what I last saw"
			right = t.health[broken].Render("✗ not live") + "  " + updated
		}
	case m.loading:
		right = t.health[changing].Render("◌ loading")
	case m.watching:
		right = t.health[healthy].Render("● live")
	default:
		right = updated
	}
	if noData && m.err == nil {
		badge, words = t.badge.Render(" uhoh "), "looking around…"
	}
	if logo {
		style := t.health[broken]
		if m.total.health() == healthy && m.err == nil {
			style = t.health[healthy]
		}
		if noData && m.err == nil {
			style = t.key
		}
		badge = style.Render("●")
	}
	if n := len(m.forwards); n == 1 {
		right = t.key.Render("⇄ "+m.forwards[0].local) + "  " + right
	} else if n > 1 {
		right = t.key.Render(fmt.Sprintf("⇄ %d ports", n)) + "  " + right
	}
	if m.opts.ReadOnly {
		right = t.key.Render("⊘ read-only") + "  " + right
	}
	right = " " + right + "  "
	return fit("  "+badge+"  "+t.strong.Render(words), m.width-ansi.StringWidth(right)) + right
}

// pathLine shows where you are, and the find text.
func (m Model) pathLine() string {
	t := m.theme
	path := []string{shortName(m.opts.Cluster)}
	if m.page != namespacesPage {
		path = append(path, m.namespace)
	}
	if m.page == podPage {
		path = append(path, m.opened.Name)
	}
	for i := range path {
		style := t.muted
		if i == len(path)-1 {
			style = t.key
		}
		path[i] = style.Render(path[i])
	}
	line := "  " + strings.Join(path, t.muted.Render(" › "))

	_, shown := m.current()
	total, what := len(m.pods[m.namespace]), "pod"
	if m.page == namespacesPage {
		total, what = len(m.namespaces), "namespace"
	}
	switch {
	case m.finding:
		line += "   " + t.key.Render("/"+m.query+"▏") + t.muted.Render(fmt.Sprintf(" %d of %d", shown, total))
	case m.page == namespacesPage:
		line += t.muted.Render("   " + plural(m.total.pods, "pod") + " in " + plural(total, what))
	case m.page == podsPage:
		line += t.muted.Render("   " + plural(total, what))
	default:
		line += t.muted.Render(fmt.Sprintf("   %d of %d", m.podList.cursor+1, total))
	}
	return line
}

// content is the main part of the open page.
func (m Model) content() []string {
	if m.picker.open {
		return m.drawPicker(m.width-2, m.rows())
	}
	noData := len(m.namespaces) == 0
	switch {
	case noData && m.loading:
		return []string{"  Connecting to " + shortName(m.opts.Cluster) + "…"}
	case noData && m.err != nil:
		return strings.Split(ansi.Wrap("  "+m.err.Error(), m.width-2, ""), "\n")
	case m.page == podPage:
		return m.podDetails()
	}

	_, count := m.current()
	switch {
	case count == 0 && m.finding:
		return []string{"  Nothing matches “" + m.query + "”"}
	case count == 0 && m.page == podsPage:
		return []string{"  No pods in " + m.namespace}
	case count == 0:
		return []string{"  No pods in this cluster"}
	case m.page == namespacesPage:
		return m.drawMap()
	default:
		return m.drawPods()
	}
}

// below is how many items are further down than the screen shows.
func (m Model) below() int {
	switch m.page {
	case podsPage:
		return max(0, len(m.shownPods)-m.podList.top-m.podRows())
	case namespacesPage:
		used, r := 0, m.namespaceList.top
		for r*m.columns() < len(m.shownNamespaces) {
			used += m.tileRowHeight(r)
			if used-1 > m.rows() {
				break
			}
			r++
		}
		return max(0, len(m.shownNamespaces)-r*m.columns())
	}
	return 0
}

// focusLine explains the highlighted tile, and says if there is more below.
func (m Model) focusLine() string {
	left, right := m.focus(), ""
	if n := m.below(); n > 0 {
		right = m.theme.key.Render("↓") + m.theme.muted.Render(fmt.Sprintf(" %d more  ", n))
	}
	return fit(left, m.width-ansi.StringWidth(right)) + right
}

func (m Model) focus() string {
	n, ok := m.selectedNamespace()
	if !ok || m.page != namespacesPage {
		return ""
	}
	kinds := map[classify.Kind]int{}
	for _, p := range m.pods[n.name] {
		kinds[p.Kind]++
	}
	words := n.summary()
	for _, t := range tools.All {
		if kinds[t.Name] > 0 {
			words += fmt.Sprintf(" · %d %s", kinds[t.Name], t.Name)
		}
	}
	return "  " + m.theme.strong.Render(n.name) + "  " + m.stateStyle(n.health()).Render(words)
}

// summary says in words what is going on in a namespace.
func (n namespace) summary() string {
	var parts []string
	for _, c := range []struct {
		count int
		word  string
	}{{n.broken, "failing"}, {n.warning, "not ready"}, {n.changing, "changing"}} {
		if c.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.count, c.word))
		}
	}
	if len(parts) == 0 {
		return "healthy"
	}
	return strings.Join(parts, ", ")
}

// drawPods lists the open namespace. The highlighted pod unfolds in place, so
// the facts are there when you need them and gone when you move on.
func (m Model) drawPods() []string {
	const kindWidth = 10
	t, width := m.theme, m.width-2

	longest, longestWords := 0, 0
	for _, p := range m.pods[m.namespace] {
		longest = max(longest, len(p.Name))
		longestWords = max(longestWords, ansi.StringWidth(describe(p)))
	}
	nameWidth := max(10, min(longest, width-4-3-longestWords-2-kindWidth))

	var lines []string
	for i := m.podList.top; i < min(len(m.shownPods), m.podList.top+m.podRows()); i++ {
		p, isSelected := m.shownPods[i], i == m.podList.cursor
		kind := ""
		if p.Kind != classify.App {
			kind = string(p.Kind)
		}
		lines = append(lines, m.row(width, isSelected, []cell{
			{m.blockStyle(p), block(p) + " "},
			{t.text, fit(p.Name, nameWidth) + "   "},
			{m.stateStyle(healthOf(p)), fit(describe(p), longestWords) + "  "},
			{t.kind[p.Kind], kind},
		}))
		if !isSelected {
			continue
		}
		facts := []string{
			fmt.Sprintf("%s   %s ready   %s   %s old", p.State, p.Ready, plural(p.Restarts, "restart"), kubernetes.Age(p.Created, time.Now())),
			"image " + p.Image,
		}
		if len(p.Name) > nameWidth {
			facts = append([]string{p.Name}, facts...)
		}
		for _, fact := range facts {
			lines = append(lines, m.row(width, true, []cell{{t.muted, "  " + fact}}))
		}
	}
	return lines
}

// podDetails is a pod's own page.
func (m Model) podDetails() []string {
	t, p := m.theme, m.opened
	status := m.blockStyle(p).Render(block(p) + " " + describe(p))
	if m.gone {
		status = t.muted.Render("This pod no longer exists. Before that: " + describe(p) + ".")
	}

	var lines []string
	for _, part := range strings.Split(ansi.Hardwrap(p.Name, max(1, m.width-4), false), "\n") {
		lines = append(lines, "  "+t.strong.Render(part))
	}
	field := func(name, value string) string {
		if value == "" {
			value = "none"
		}
		return "  " + t.muted.Render(fit(name, 12)) + value
	}
	kind := string(p.Kind)
	if p.Port != "" {
		kind += " on port " + p.Port
	}
	return append(lines, "  "+status, "",
		field("Kubernetes", p.State),
		field("Ready", p.Ready+" containers"),
		field("Restarts", fmt.Sprint(p.Restarts)),
		field("Age", kubernetes.Age(p.Created, time.Now())),
		field("Type", kind),
		field("Image", p.Image),
		field("Node", p.Node),
	)
}

type cell struct {
	style lipgloss.Style
	text  string
}

// row draws one line of a table. The highlight covers the whole width.
func (m Model) row(width int, isSelected bool, cells []cell) string {
	bar := "  "
	if isSelected {
		bar = "▌ "
	}
	cells = append([]cell{{m.theme.key, bar}}, cells...)

	line, used := "", 0
	for _, c := range cells {
		used += ansi.StringWidth(c.text)
		if isSelected {
			c.style = c.style.Background(m.theme.selected).Bold(true)
		}
		line += c.style.Render(c.text)
	}
	if rest := width - used; isSelected && rest > 0 {
		line += lipgloss.NewStyle().Background(m.theme.selected).Render(strings.Repeat(" ", rest))
	}
	return fit(line, width)
}

// stateStyle keeps healthy rows quiet, so the problems stand out.
func (m Model) stateStyle(h health) lipgloss.Style {
	if h == healthy {
		return m.theme.muted
	}
	return m.theme.health[h]
}

// commandLine shows the kubectl version of this page, so you learn it as you
// go. When something is wrong, it shows the reason instead.
func (m Model) commandLine() string {
	if m.notice != "" {
		if strings.HasPrefix(m.notice, "done: ") {
			return m.theme.health[healthy].Render("  ✓ " + m.notice)
		}
		return m.theme.health[warning].Render("  ! " + m.notice)
	}
	if m.err != nil && len(m.namespaces) > 0 {
		reason := strings.ReplaceAll(m.err.Error(), "\n", " ")
		return m.theme.health[broken].Render("  ✗ " + reason)
	}
	if m.data != nil {
		return m.theme.muted.Render("  " + m.dataCommand())
	}
	if m.paper != nil && m.paper.command == "" {
		return ""
	}
	return m.theme.muted.Render("  $ " + m.command())
}

func (m Model) command() string {
	command := ""
	if m.change != nil {
		command = m.change.change.Command
	} else if m.logs != nil {
		command = m.logCommand()
	} else if m.paper != nil {
		command = m.paper.command
	} else {
		return m.layoutNow().command(m)
	}
	if m.opts.Context != "" && command != "" {
		command += " --context " + m.opts.Context
	}
	if m.logs != nil && m.change == nil {
		command += m.logs.grepCommand()
	}
	return command
}

// keysLine lists the keys that work right now.
func (m Model) keysLine() string {
	problem := [2]string{"n", "next problem"}
	var keys [][2]string
	switch {
	case m.picker.open:
		keys = [][2]string{{"type", "to find"}, {"↑↓", "move"}, {"enter", "choose"}, {"esc", "close"}}
	case m.logs != nil:
		keys = m.logKeys()
	case m.change != nil:
		keys = m.changeKeys()
	case m.paper != nil:
		keys = m.paperKeys()
	case m.data != nil:
		keys = m.dataKeys()
	case m.finding:
		keys = [][2]string{{"type", "to find"}, {"↑↓", "move"}, {"enter", "open"}, {"esc", "clear"}}
	default:
		keys = m.layoutNow().keys(m, problem)
	}
	if m.total.health() == healthy { // nothing to jump to
		keys = slices.DeleteFunc(keys, func(k [2]string) bool { return k == problem })
	}

	var parts []string
	for _, k := range keys {
		parts = append(parts, m.theme.key.Render(k[0])+" "+m.theme.muted.Render(k[1]))
	}
	return "  " + strings.Join(parts, "  ")
}

// shortName removes the long prefixes that Google and Amazon add, such as
// gke_project_zone_cluster.
func shortName(cluster string) string {
	if parts := strings.SplitN(cluster, "_", 4); len(parts) == 4 && parts[0] == "gke" {
		return parts[3]
	}
	if _, name, ok := strings.Cut(cluster, ":cluster/"); ok && strings.HasPrefix(cluster, "arn:") {
		return name
	}
	return cluster
}

func plural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

// cut shortens text that is too long.
func cut(s string, width int) string {
	return ansi.Truncate(s, max(0, width), "…")
}

// fit cuts or pads text to an exact width.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = cut(s, width)
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}
