package app

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	sidebarWidth    = 18
	sidebarMinWidth = 90 // on a narrower screen, the sidebar shows only while you use it
)

// bodyRows is the space between the top 3 and the bottom 2 lines.
func (m Model) bodyRows() int { return max(1, m.height-5) }

func (m Model) hasSidebar() bool { return m.width >= sidebarMinWidth || m.desk.onSidebar }

func (m Model) mainWidth() int {
	if m.hasSidebar() {
		return max(1, m.width-sidebarWidth-3)
	}
	return m.width
}

// deskListRows is how many rows the open list has room for.
func (m Model) deskListRows() int {
	if m.desk.place == overviewPlace {
		return m.problemRows()
	}
	return max(1, m.bodyRows()-1) // the column names
}

func (m Model) drawDesk() string {
	t := m.theme
	rule := strings.Repeat("─", m.width)
	if m.hasSidebar() && m.width > sidebarWidth+2 {
		rule = strings.Repeat("─", sidebarWidth+1) + "┬" + strings.Repeat("─", m.width-sidebarWidth-2)
	}
	lines := m.withLogo(func(m Model, logo bool) [2]string { return [2]string{m.headline(logo), m.deskBar()} })
	lines = append(lines, t.muted.Render(rule))

	main, sidebar := m.deskMain(m.mainWidth(), m.bodyRows()), m.sidebar()
	for i := range m.bodyRows() {
		line := ""
		if m.hasSidebar() {
			if i < len(sidebar) {
				line = sidebar[i]
			}
			line = fit(line, sidebarWidth+1) + t.muted.Render("│") + " "
		}
		if i < len(main) {
			line += main[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, m.commandLine(), m.keysLine())
	lines = lines[:min(len(lines), m.height)]
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	return strings.Join(lines, "\n")
}

// deskBar says what you are looking at.
func (m Model) deskBar() string {
	t, d := m.theme, m.desk
	namespace := d.namespace
	if namespace == "" {
		namespace = "all"
	}
	line := "  " + t.key.Render(d.title())
	if d.detail != nil {
		line += t.muted.Render(" › ") + t.strong.Render(d.detail.row.Name)
	}
	switch {
	case m.finding:
		line += "  " + t.key.Render("/"+m.query+"▏") + t.muted.Render(fmt.Sprintf(" %d of %d", len(d.rows), d.total))
	case d.detail == nil && d.place != overviewPlace && (d.tableLoaded || d.isLive()):
		line += t.muted.Render(fmt.Sprintf(" %d", d.total))
	}
	right := t.muted.Render("cluster ") + shortName(m.opts.Cluster) + t.muted.Render("   namespace ") + namespace + "  "
	return fit(line, m.width-ansi.StringWidth(right)) + right
}

func (m Model) deskMain(width, height int) []string {
	noData := len(m.namespaces) == 0
	switch {
	case m.picker.open:
		return m.drawPicker(width, height)
	case m.help:
		return m.drawHelp()
	case m.desk.detail != nil:
		return m.drawDetail(width, height)
	case m.desk.isLive() && noData && m.err != nil:
		return strings.Split(ansi.Wrap(m.err.Error(), width-2, ""), "\n")
	case m.desk.isLive() && noData && m.loading:
		return []string{"Connecting to " + shortName(m.opts.Cluster) + "…"}
	case m.desk.place == overviewPlace:
		return m.drawOverview(width, height)
	default:
		return m.drawTable(width, height)
	}
}

func (m Model) drawTable(width, height int) []string {
	t, d := m.theme, m.desk
	view, _ := d.view()
	if len(d.rows) == 0 {
		switch {
		case d.tableErr != nil:
			return strings.Split(ansi.Wrap("✗ "+d.tableErr.Error(), width-2, ""), "\n")
		case !d.isLive() && !d.tableLoaded:
			return []string{t.muted.Render("Loading…")}
		case m.query != "":
			return []string{"Nothing matches “" + m.query + "”"}
		case view.empty != "":
			return []string{view.empty}
		case d.namespace != "" && (d.isLive() || d.resource().Namespaced):
			return []string{"No " + d.title() + " in " + d.namespace}
		default:
			return []string{"No " + d.title() + " here"}
		}
	}

	columns, showNamespace := d.columns, d.namespace == "" && d.resource().Namespaced
	if showNamespace {
		columns = append([]string{"NAMESPACE"}, columns...)
	}
	titles := slices.Clone(columns)
	for i := range titles {
		if d.isPods() && strings.EqualFold(titles[i], podSorts[d.sort]) {
			titles[i] += "↓"
		}
	}
	cellsOf := func(r deskRow) []string {
		cells := r.row.Cells
		if len(cells) > len(d.columns) {
			// Drop the wide columns. They are in the details.
			cells = nil
			for i, c := range d.table.Columns {
				if !c.Wide && i < len(r.row.Cells) {
					cells = append(cells, r.row.Cells[i])
				}
			}
		}
		if showNamespace {
			cells = append([]string{r.row.Namespace}, cells...)
		}
		return cells
	}

	widths := make([]int, len(columns))
	for i, c := range titles {
		widths[i] = ansi.StringWidth(c)
	}
	for _, r := range d.rows {
		for i, c := range cellsOf(r) {
			if i < len(widths) {
				widths[i] = max(widths[i], ansi.StringWidth(c))
			}
		}
	}
	shrink(widths, width-4) // 2 for the highlight bar, 2 for the symbol

	header := "    "
	for i, c := range titles {
		header += fit(c, widths[i]) + "  "
	}
	lines := []string{t.muted.Render(header)}
	for i := d.list.top; i < min(len(d.rows), d.list.top+height-1); i++ {
		r := d.rows[i]
		symbol, symbolStyle := [...]string{"✗", "▲", "◌", "■"}[r.health], t.health[r.health]
		if r.finished {
			symbol, symbolStyle = "□", t.muted
		}
		cells := []cell{{symbolStyle, symbol + " "}}
		for j, text := range cellsOf(r) {
			if j >= len(widths) {
				break
			}
			style := t.muted
			switch columns[j] {
			case "NAME", "LAST SEEN", "WHAT", "OBJECT":
				style = t.text
			case "STATUS", "READY", "PODS READY", "ROLLOUT", "LAST RUN", "PRESSURE", "TYPE", "PORT", "REASON", "ADVICE", "WHAT CAN GO WRONG", "WHAT IT MAY DO":
				style = m.stateStyle(r.health)
				if (columns[j] == "TYPE" || columns[j] == "PORT") && r.kind != classify.App {
					style = t.kind[r.kind]
				}
			}
			cells = append(cells, cell{style, fit(text, widths[j]) + "  "})
		}
		lines = append(lines, m.row(width, i == d.list.cursor && !d.onSidebar, cells))
	}
	return lines
}

// shrink makes the widest columns narrower until everything fits.
func shrink(widths []int, room int) {
	total := 0
	for i := range widths {
		widths[i] = min(widths[i], 200)
		total += widths[i] + 2
	}
	for total > room {
		widest := 0
		for i := range widths {
			if widths[i] > widths[widest] {
				widest = i
			}
		}
		if widths[widest] <= 4 {
			return // too narrow for everything, so the last columns are cut off
		}
		widths[widest]--
		total--
	}
}

// problemRows is the space for the problems on the overview.
func (m Model) problemRows() int {
	return max(1, min(8, (m.bodyRows()-14)/2))
}

func (m Model) drawOverview(width, height int) []string {
	t, d := m.theme, m.desk
	heading := func(s string) string { return t.muted.Render(ruled("  "+s, width-1)) }
	var lines []string

	// How full is the cluster?
	if d.usageKnown {
		used, capacity := d.usage.Total()
		lines = append(lines,
			m.gauge("CPU", share(used.CPU, capacity.CPU), fmt.Sprintf("%s of %s cores", cores(used.CPU), cores(capacity.CPU)), d.cpu, width),
			m.gauge("Memory", share(used.Memory, capacity.Memory), memoryText(used.Memory)+" of "+memoryText(capacity.Memory), d.mem, width))
	} else if d.usageErr != nil {
		lines = append(lines, "  CPU and memory are not available", "  "+t.muted.Render(strings.ReplaceAll(d.usageErr.Error(), "\n", " ")))
	} else {
		lines = append(lines, "  "+t.muted.Render("Loading CPU and memory…"), "")
	}
	lines = append(lines, m.podSummary(), m.nodeSummary())
	if len(d.unanswered) > 0 {
		lines = append(lines, m.brokenSummary("Services", "no ready pods", d.unanswered))
	}
	if len(d.stuck) > 0 {
		lines = append(lines, m.brokenSummary("Rollouts", "stuck", m.stuckNames()))
	}
	if len(d.crons) > 0 {
		lines = append(lines, m.brokenSummary("CronJobs", "not fine", d.crons))
	}
	lines = append(lines, "")

	// What is wrong?
	lines = append(lines, heading(fmt.Sprintf("NEEDS ATTENTION  %d", d.total)))
	if len(d.rows) == 0 {
		words := "Nothing. All pods are fine."
		if m.finding {
			words = "Nothing matches “" + m.query + "”"
		}
		lines = append(lines, "  "+words)
	}
	shown := d.rows[min(d.list.top, len(d.rows)):min(len(d.rows), d.list.top+m.problemRows())]
	nameWidth := 0 // the reason stands right behind the longest name
	for _, r := range shown {
		nameWidth = max(nameWidth, ansi.StringWidth(r.row.Namespace+"/"+r.row.Name))
	}
	nameWidth = min(nameWidth, max(10, width-4-34))
	reasons, reasonWidth := make([]string, len(shown)), 0
	for i, r := range shown {
		p, _ := m.podAt(r.row)
		reasons[i] = describe(p)
		reasonWidth = max(reasonWidth, ansi.StringWidth(reasons[i]))
	}
	for i, r := range shown {
		p, _ := m.podAt(r.row)
		lines = append(lines, m.row(width, d.list.top+i == d.list.cursor && !d.onSidebar, []cell{
			{m.blockStyle(p), block(p) + " "},
			{t.text, fit(r.row.Namespace+"/"+r.row.Name, nameWidth) + "   "},
			{t.health[r.health], fit(reasons[i], reasonWidth) + "   "},
			{t.muted, usefulPart(m.sinceWords(p), width-10-nameWidth-reasonWidth)},
		}))
	}

	// Who uses the most?
	lines = append(lines, "")
	half := (width - 3) / 2
	cpu := m.topPods("TOP CPU", half, func(a kubernetes.Amount) int64 { return a.CPU }, cpuText)
	memory := m.topPods("TOP MEMORY", half, func(a kubernetes.Amount) int64 { return a.Memory }, memoryText)
	for i := range cpu {
		lines = append(lines, fit(cpu[i], half)+"  "+memory[i])
	}

	// What changed? Most problems start with a change.
	if room := height - len(lines) - 5; room > 1 && len(d.changes) > 0 {
		lines = append(lines, "", heading("RECENT CHANGES"))
		var news [][4]string
		for _, r := range d.changes[:min(len(d.changes), room)] {
			news = append(news, [4]string{kubernetes.Age(r.Created, time.Now()), r.Cells[1], r.Namespace + "/" + r.Name, r.Cells[3]})
		}
		lines = append(lines, m.newsLines(news, t.key.Bold(false), width)...)
	}

	// What did Kubernetes complain about?
	lines = append(lines, "", heading("RECENT WARNINGS"))
	switch {
	case d.warnErr != nil:
		lines = append(lines, "  "+strings.ReplaceAll(d.warnErr.Error(), "\n", " "))
	case len(d.warnings) == 0:
		lines = append(lines, "  None in about the last hour")
	}
	var news [][4]string
	for _, e := range d.warnings[:max(0, min(len(d.warnings), height-len(lines)))] {
		news = append(news, [4]string{kubernetes.Age(e.Last, time.Now()), e.Reason, e.Namespace + "/" + e.Object, e.Message})
	}
	return append(lines, m.newsLines(news, t.health[warning], width)...)
}

// newsLines puts when, what, where and the details of each item in columns.
func (m Model) newsLines(news [][4]string, what lipgloss.Style, width int) []string {
	where := 0
	for _, n := range news {
		where = max(where, ansi.StringWidth(n[2]))
	}
	where = min(where, max(10, (width-26)*3/5)) // leave room for the details
	var lines []string
	for _, n := range news {
		lines = append(lines, "  "+m.theme.muted.Render(fit(n[0], 5))+what.Render(fit(n[1], 17))+"  "+
			fit(n[2], where)+"   "+m.theme.muted.Render(strings.ReplaceAll(n[3], "\n", " ")))
	}
	return lines
}

// labelWidth is the space for the names on top of the overview.
const labelWidth = 10

func (m Model) gauge(name string, full float64, words string, trend []float64, width int) string {
	const size = 24
	style := m.theme.key
	switch {
	case full >= 0.9:
		style = m.theme.health[broken]
	case full >= 0.75:
		style = m.theme.health[warning]
	}
	filled := max(0, min(size, int(full*size+0.5)))
	line := "  " + fit(name, labelWidth) + style.Render(strings.Repeat("█", filled)) + m.theme.muted.Render(strings.Repeat("░", size-filled)) +
		fmt.Sprintf(" %3.0f%%  ", full*100) + m.theme.muted.Render(fit(words, 22))
	if len(trend) > 1 {
		line += m.theme.key.Render(sparkline(trend)) + m.theme.muted.Render(" since you opened")
	}
	return line
}

// useTrend is a small chart of one pod. The top is its limit, or else the most it used.
func (m Model) useTrend(trend []kubernetes.Amount, value func(kubernetes.Amount) int64, limit int64, words func(int64) string) string {
	most := limit
	for _, a := range trend {
		most = max(most, value(a))
	}
	var values []float64
	for _, a := range trend {
		values = append(values, share(value(a), most))
	}
	line := ""
	if len(values) > 1 {
		line = m.theme.key.Render(sparkline(values)) + "  "
	}
	if limit > 0 {
		return line + m.theme.muted.Render("limit "+words(limit))
	}
	return line + m.theme.muted.Render("no limit")
}

// sparkline draws values from 0 to 1 as a tiny chart.
func sparkline(values []float64) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, v := range values {
		b.WriteRune(bars[max(0, min(len(bars)-1, int(v*float64(len(bars)))))])
	}
	return b.String()
}

func (m Model) podSummary() string {
	t, counts := m.theme, map[string]int{}
	total := 0
	for _, n := range m.namespaces {
		if m.desk.namespace != "" && m.desk.namespace != n.name {
			continue
		}
		for _, p := range m.pods[n.name] {
			counts[block(p)]++
			total++
		}
	}
	line := "  " + fit("Pods", labelWidth) + fmt.Sprint(total)
	for _, c := range []struct {
		sign, word string
		style      lipgloss.Style
	}{
		{"■", "running", t.health[healthy]}, {"✗", "failing", t.health[broken]}, {"▲", "not ready", t.health[warning]},
		{"◌", "changing", t.health[changing]}, {"□", "finished", t.muted},
	} {
		if counts[c.sign] > 0 {
			line += "   " + c.style.Render(c.sign) + fmt.Sprintf(" %d ", counts[c.sign]) + t.muted.Render(c.word)
		}
	}
	return line
}

// nodeSummary counts the nodes, and names the ones with trouble.
func (m Model) nodeSummary() string {
	nodes := m.desk.nodes
	if len(nodes) == 0 {
		return ""
	}
	ready := 0
	var bad, full []string
	for _, n := range nodes {
		switch {
		case !n.Ready:
			bad = append(bad, n.Name+" not ready")
			continue
		case len(n.Trouble) == 0:
		case strings.HasPrefix(n.Trouble[0], kubernetes.AlmostFull):
			full = append(full, n.Name+" "+n.Trouble[0])
		default:
			bad = append(bad, n.Name+" "+strings.Join(n.Trouble, " and "))
		}
		ready++
	}
	line := "  " + fit("Nodes", labelWidth) + fmt.Sprintf("%d of %d ready", ready, len(nodes))
	if len(bad) > 0 {
		line += "   " + m.theme.health[broken].Render("✗ "+firstFew(bad))
	}
	if len(full) > 0 {
		line += "   " + m.theme.health[warning].Render("▲ "+firstFew(full))
	}
	return line
}

// firstFew names two things, and counts the others.
func firstFew(names []string) string {
	const most = 2
	words := strings.Join(names[:min(most, len(names))], ", ")
	if more := len(names) - most; more > 0 {
		words += fmt.Sprintf(" and %d more", more)
	}
	return words
}

// stuckNames are the stuck Deployments, with what is wrong with their pods.
func (m Model) stuckNames() []string {
	names := slices.Clone(m.desk.stuck)
	for i, full := range names {
		namespace, name, _ := strings.Cut(full, "/")
		for _, p := range m.pods[namespace] { // the worst is first
			if p.Owner == "Deployment/"+name && healthOf(p) != healthy {
				names[i] += " (" + describe(p) + ")"
				break
			}
		}
	}
	return names
}

// brokenSummary names a few things of one kind that are broken.
func (m Model) brokenSummary(kind, what string, names []string) string {
	return "  " + fit(kind, labelWidth) + m.theme.health[broken].Render("✗ "+what+": ") + firstFew(names)
}

// topPods returns exactly 6 lines: a heading and the 5 biggest pods.
func (m Model) topPods(title string, width int, value func(kubernetes.Amount) int64, text func(int64) string) []string {
	type entry struct {
		name  string
		value int64
	}
	var all []entry
	for name, a := range m.desk.usage.Pods {
		if m.desk.namespace == "" || strings.HasPrefix(name, m.desk.namespace+"/") {
			all = append(all, entry{name, value(a)})
		}
	}
	slices.SortFunc(all, func(a, b entry) int {
		if a.value != b.value {
			return int(max(-1, min(1, b.value-a.value)))
		}
		return strings.Compare(a.name, b.name)
	})
	lines := []string{m.theme.muted.Render(ruled("  "+title, width-1))}
	for i := range 5 {
		line := ""
		if i < len(all) {
			line = "  " + fit(all[i].name, width-12) + " " + m.theme.key.Render(fmt.Sprintf("%8s", text(all[i].value)))
		}
		lines = append(lines, line)
	}
	return lines
}

func (m Model) drawDetail(width, height int) []string {
	t, d := m.theme, m.desk.detail
	tabs := ""
	for i, name := range d.tabs {
		if i == d.tab {
			tabs += t.badge.Render(" "+name+" ") + " "
		} else {
			tabs += t.muted.Render(" "+name+" ") + " "
		}
	}
	content, room := m.detailLines(width), max(1, height-3)
	top := max(0, min(d.top, len(content)-room))
	end := min(len(content), top+room)
	lines := append([]string{tabs, ""}, content[top:end]...)
	if hidden := len(content) - end; hidden > 0 {
		lines = append(lines, t.muted.Render(fmt.Sprintf("↓ %d more lines", hidden)))
	}
	return lines
}

// detailLines is the whole text of the open tab.
func (m Model) detailLines(width int) []string {
	t, d := m.theme, m.desk.detail
	switch {
	case d.loading:
		return []string{t.muted.Render("Loading…")}
	case d.err != nil:
		return strings.Split(ansi.Wrap("✗ "+d.err.Error(), width-2, ""), "\n")
	}
	switch d.tabs[d.tab] {
	case "YAML":
		var lines []string
		for _, line := range strings.Split(strings.TrimRight(d.yaml, "\n"), "\n") {
			for _, part := range strings.Split(ansi.Hardwrap(line, max(1, width-1), true), "\n") {
				lines = append(lines, colourYAML(t, part))
			}
		}
		return lines
	case "Events":
		if len(d.events) == 0 {
			return []string{"No events. Kubernetes keeps them for about an hour."}
		}
		var lines []string
		for _, e := range d.events {
			style := t.text
			if e.Warning {
				style = t.health[warning]
			}
			times := ""
			if e.Count > 1 {
				times = fmt.Sprintf("  %d times", e.Count)
			}
			lines = append(lines, t.muted.Render(fit(kubernetes.Age(e.Last, time.Now())+" ago", 9))+style.Render(e.Reason)+t.muted.Render(times))
			for _, part := range strings.Split(ansi.Wrap(e.Message, max(1, width-11), ""), "\n") {
				lines = append(lines, strings.Repeat(" ", 9)+part)
			}
		}
		return lines
	case "Connected":
		return m.connectedLines(width)
	case "History":
		if len(d.revisions) == 0 {
			return []string{"No history kept"}
		}
		var lines []string
		for _, r := range d.revisions {
			sign, style := "○", t.muted
			if r.Current {
				sign, style = "●", t.key
			}
			lines = append(lines, style.Render(sign+" "+fit(fmt.Sprintf("revision %d", r.Number), 14))+
				t.muted.Render(fit(kubernetes.Age(r.When, time.Now())+" ago", 10))+r.What)
		}
		return lines
	}
	return m.facts(width)
}

// connectedLines shows what the pod works with, in groups.
func (m Model) connectedLines(width int) []string {
	t, links := m.theme, m.desk.detail.links
	if len(links) == 0 {
		return []string{"Nothing found"}
	}
	var lines []string
	for i, l := range links {
		if i == 0 || l.Group != links[i-1].Group {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, t.muted.Render(strings.ToUpper(l.Group)))
		}
		line := "  " + l.Name + "  " + t.muted.Render(l.Note)
		if l.Missing {
			line = t.health[broken].Render("✗ " + l.Name + "  " + l.Note)
		}
		lines = append(lines, strings.Split(ansi.Wrap(line, max(1, width-1), ""), "\n")...)
	}
	return lines
}

func (m Model) facts(width int) []string {
	t, d := m.theme, m.desk.detail
	var lines []string
	field := func(name, value string) {
		if value == "" {
			return
		}
		for i, part := range strings.Split(ansi.Wrap(value, max(1, width-18), ""), "\n") {
			if i > 0 {
				name = ""
			}
			lines = append(lines, t.muted.Render(fit(name, 16))+part)
		}
	}

	if d.resource.Name == kubernetes.Pods.Name {
		// Pods are live, so this page changes while you look at it.
		i := slices.IndexFunc(m.pods[d.row.Namespace], func(p kubernetes.Pod) bool { return p.Name == d.row.Name })
		if i < 0 {
			return []string{"This pod no longer exists."}
		}
		p := m.pods[d.row.Namespace][i]
		lines = append(lines, m.blockStyle(p).Render(block(p)+" "+describe(p)), "")
		field("Namespace", p.Namespace)
		field("Kubernetes", p.State)
		field("Ready", p.Ready+" containers")
		field("Restarts", fmt.Sprint(p.Restarts))
		if use, ok := m.desk.usage.Pods[p.Namespace+"/"+p.Name]; ok {
			trend := m.desk.podUse[p.Namespace+"/"+p.Name]
			field("CPU", fit(cpuText(use.CPU)+" of a core", 20)+m.useTrend(trend, func(a kubernetes.Amount) int64 { return a.CPU }, p.Limits.CPU, cpuText))
			field("Memory", fit(memoryText(use.Memory), 20)+m.useTrend(trend, func(a kubernetes.Amount) int64 { return a.Memory }, p.Limits.Memory, memoryText))
		}
		field("Age", kubernetes.Age(p.Created, time.Now()))
		field("Type", string(p.Kind))
		if p.Port != "" {
			field("Port", p.Port)
		}
		field("Image", p.Image)
		field("Node", p.Node)
		field("Last change", m.changeFact(p))
		field("Check-up", strings.Join(m.podRisks(p), ", "))
		if counts(p) {
			field("Security", strings.Join(securityWords(p.Risks), ", "))
		}
		return lines
	}

	field("Namespace", d.row.Namespace)
	for i, c := range d.columns {
		if i < len(d.row.Cells) {
			field(c.Name, d.row.Cells[i])
		}
	}
	if len(d.row.Labels) > 0 {
		lines = append(lines, "", t.muted.Render("LABELS"))
		var labels []string
		for name, value := range d.row.Labels {
			labels = append(labels, name+"="+value)
		}
		slices.Sort(labels)
		lines = append(lines, labels...)
	}
	return lines
}

var yamlKey = regexp.MustCompile(`^(\s*(?:- )*)([^\s:'"][^:]*:)( .*)?$`)

func colourYAML(t styles, line string) string {
	parts := yamlKey.FindStringSubmatch(line)
	if parts == nil {
		return line
	}
	return parts[1] + t.key.Bold(false).Render(parts[2]) + parts[3]
}

func (m Model) drawHelp() []string {
	t := m.theme
	var lines []string
	for _, k := range [][2]string{
		{"", "MOVE"}, {"↑↓ or j k", "up and down"}, {"pgup pgdn", "one page"}, {"home end", "first and last"},
		{"←", "go to the sidebar"}, {"pgup pgdn", "in the sidebar: other group"}, {"enter", "open"}, {"esc", "back"},
		{"", "FIND"}, {"/", "find in this list"}, {":", "go to anything: views, namespaces, clusters, pods, your history"},
		{"f", "choose a namespace"}, {"c", "switch cluster"}, {"n  N", "next or previous problem"},
		{"", "SHOW"}, {"l", "logs of a pod, or of all pods of a Deployment, a Service and so on"}, {"enter", "on a Postgres or Redis pod: open the database"}, {"p", "open it as a pod instead"}, {"", "DO"}, {"a", "actions: shell, forward a port, restart, scale, change image, go back, edit"}, {"s", "sort pods by problems, CPU, memory, restarts or age"}, {"tab", "next tab of an open item"},
		{"r", "refresh now"}, {"t", "switch the layout: workspace or map"}, {"T", "choose other colours"}, {"q", "quit"},
	} {
		if k[0] == "" {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, t.muted.Render(k[1]))
			continue
		}
		lines = append(lines, t.key.Render(fit(k[0], 14))+k[1])
	}
	return lines
}

func (m Model) deskCommand() string {
	d := m.desk
	namespace := func(name string, r kubernetes.Resource) string {
		switch {
		case !r.Namespaced:
			return ""
		case name == "":
			return " -A"
		default:
			return " -n " + name
		}
	}
	command, contextFlag := "", " --context "
	r := d.resource()
	view, isView := d.view()
	switch {
	case d.detail != nil:
		r = d.detail.resource
		row, where := d.detail.row, namespace(d.detail.row.Namespace, r)
		target := r.Singular + "/" + row.Name
		switch d.detail.tabs[d.detail.tab] {
		case "Connected":
			command = "kubectl get services,ingresses,configmaps,secrets,pvc" + where
		case "YAML":
			command = "kubectl get " + target + where + " -o yaml"
		case "Events":
			command = "kubectl events --for " + target + where
		case "History":
			command = "kubectl rollout history " + target + where
		default:
			command = "kubectl describe " + target + where
		}
		if r.Name == kubernetes.Helm.Name {
			command = "helm history " + row.Name + where
		}
		if r.Name == kubernetes.Changes.Name {
			command = "kubectl describe " + strings.TrimPrefix(row.Name, "helm/") + where
			if !strings.Contains(row.Name, "/") {
				command = "kubectl rollout history deployment/" + row.Name + where
			}
		}
		if r.Name == kubernetes.Events.Name {
			command = "kubectl events --for " + row.Name + where
		}
	case d.place == overviewPlace:
		command = "kubectl top nodes"
	case r.Name == kubernetes.Helm.Name:
		command = "helm list" + namespace(d.namespace, r)
	case isView:
		command = view.command + namespace(d.namespace, r)
	case r.Name == kubernetes.Changes.Name:
		command = "kubectl get replicasets" + namespace(d.namespace, r) + " --sort-by=.metadata.creationTimestamp"
	default:
		command = "kubectl get " + r.Name + namespace(d.namespace, r)
	}
	if r.Name == kubernetes.Helm.Name {
		contextFlag = " --kube-context "
	}
	if m.opts.Context != "" {
		command += contextFlag + m.opts.Context
	}
	return command
}

func (m Model) deskKeys(problem [2]string) [][2]string {
	d := m.desk
	switch {
	case m.help:
		return [][2]string{{"any key", "close"}}
	case d.onSidebar:
		return [][2]string{{"↑↓", "move"}, {"pgup/pgdn", "group"}, {"enter", "open"}, {"esc", "back"}, {":", "go to"}, {"t", "map"}, {"?", "all keys"}, {"q", "quit"}}
	case d.detail != nil:
		keys := [][2]string{{"tab", "next tab"}, {"↑↓", "scroll"}}
		if d.detail.resource.Name == kubernetes.Pods.Name {
			keys = append(keys, [2]string{"l", "logs"})
			if p, ok := m.podAt(d.detail.row); ok && p.Kind != classify.App {
				keys = append(keys, [2]string{"d", "open " + string(p.Kind)})
			}
		} else if d.detail.resource.HasPods() {
			keys = append(keys, [2]string{"l", "logs of all its pods"})
		}
		return append(keys, [2]string{"a", "actions"}, problem, [2]string{"esc", "back"}, [2]string{":", "go to"}, [2]string{"?", "all keys"}, [2]string{"q", "quit"})
	}
	keys := [][2]string{{"↑↓", "move"}, {"enter", "open"}}
	if r, ok := m.selectedRow(); ok && d.isPods() {
		if p, found := m.podAt(r.row); found && opensData(p) {
			keys = [][2]string{{"↑↓", "move"}, {"enter", "open " + string(p.Kind)}, {"p", "pod"}}
		}
	}
	if d.isLive() || d.resource().HasPods() {
		keys = append(keys, [2]string{"l", "logs"})
	}
	keys = append(keys, [][2]string{{"←", "sidebar"}, {"/", "find"}, {":", "go to"}}...)
	if d.isPods() {
		keys = append(keys, [2]string{"s", "sort"})
	}
	return append(keys, problem, [2]string{"a", "actions"}, [2]string{"f", "namespace"}, [2]string{"t", "map"}, [2]string{"?", "all keys"})
}

func cores(milli int64) string { return fmt.Sprintf("%.1f", float64(milli)/1000) }

func cpuText(milli int64) string { return fmt.Sprintf("%dm", milli) }

func memoryText(bytes int64) string {
	const mebi, gibi = 1 << 20, 1 << 30
	if bytes >= 10*gibi {
		return fmt.Sprintf("%.0f Gi", float64(bytes)/gibi)
	}
	if bytes >= gibi {
		return fmt.Sprintf("%.1f Gi", float64(bytes)/gibi)
	}
	return fmt.Sprintf("%.0f Mi", float64(bytes)/mebi)
}
