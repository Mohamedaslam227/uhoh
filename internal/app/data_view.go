package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	maxColumnWidth = 48
	aboveRows      = 5
)

// oneLine makes a value from a database safe to print on one line.
func oneLine(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == unicode.ReplacementChar }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

func (m Model) drawData() string {
	t := m.theme
	lines := m.withLogo(func(m Model, _ bool) [2]string { return [2]string{m.dataHeadline(), m.dataTabs()} })
	lines = append(lines, t.muted.Render(strings.Repeat("─", m.width)))
	body := m.dataBody()
	for i := range m.bodyRows() {
		line := ""
		if i < len(body) {
			line = body[i]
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

func (m Model) dataHeadline() string {
	t, v := m.theme, m.data
	name, right := "data", ""
	switch {
	case v.session != nil:
		name = v.session.Title()
		right = t.health[healthy].Render("● connected")
		if v.level().loadErr != nil {
			right = t.health[broken].Render("✗ no answer")
		}
	case v.connecting:
		right = t.health[changing].Render("◌ connecting")
	case v.form != nil:
		right = t.health[warning].Render("needs a login")
	}
	if v.session == nil && v.db.Kind != "" {
		name = string(v.db.Kind)
	}
	path := t.muted.Render(shortName(m.opts.Cluster)+" › "+v.namespace+" › ") + t.strong.Render(v.pod)
	if v.db.Port > 0 {
		path += t.muted.Render("   port ") + t.key.Render(kubernetes.PortText(v.db.Port, v.db.Source))
	}
	if v.session != nil && v.login.Database != "" {
		path += t.muted.Render("   database ") + t.key.Render(oneLine(v.login.Database))
	}
	right = " " + right + "  "
	return fit("  "+t.badge.Render(" "+name+" ")+"  "+path, m.width-ansi.StringWidth(right)) + right
}

// dataTabs shows the tabs, or the path once you open something.
func (m Model) dataTabs() string {
	t, v := m.theme, m.data
	if v.session == nil {
		return ""
	}
	line := " "
	if len(v.levels) == 1 {
		line += m.tabBar(v.session.Tabs(), v.tab, m.width-4)
	} else {
		line += " " + t.muted.Render(v.session.Tabs()[v.tab])
		for i, level := range v.levels[1:] {
			style := t.muted
			if i == len(v.levels)-2 {
				style = t.key
			}
			line += t.muted.Render(" › ") + style.Render(oneLine(level.name))
		}
		if v.level().structure {
			line += t.muted.Render(" › ") + t.key.Render("structure")
		}
	}
	l := v.level()
	if l.finding || l.find.text != "" {
		text := "/" + l.find.text
		if l.finding {
			text += "▏"
		}
		line += "  " + t.key.Render(oneLine(text))
	}
	return line
}

// tabBar shows the tabs around the open one. Arrows say that there are more.
func (m Model) tabBar(names []string, open, width int) string {
	t := m.theme
	room := func(from, to int) int {
		n := 0
		for _, name := range names[from:to] {
			n += ansi.StringWidth(name) + 3
		}
		if from > 0 {
			n += 2
		}
		if to < len(names) {
			n += 2
		}
		return n
	}
	from, to := 0, len(names)
	for to > open+1 && room(from, to) > width {
		to--
	}
	for from < open && room(from, to) > width {
		from++
	}
	line := ""
	if from > 0 {
		line = t.muted.Render("‹ ")
	}
	for i := from; i < to; i++ {
		style := t.muted
		if i == open {
			style = t.badge
		}
		line += style.Render(" "+names[i]+" ") + " "
	}
	if to < len(names) {
		line += t.muted.Render("› ")
	}
	return line
}

func (m Model) dataBody() []string {
	t, v := m.theme, m.data
	wrap := func(text string) []string {
		return strings.Split(ansi.Wrap(text, max(1, m.width-4), ""), "\n")
	}
	switch {
	case v.form != nil:
		return m.drawForm()
	case v.err != nil:
		lines := []string{""}
		for _, line := range wrap("✗ " + v.err.Error()) {
			lines = append(lines, "  "+oneLine(line))
		}
		return append(lines, "", "  "+t.muted.Render("r tries again, c lets you type the user, password and port"))
	case v.session == nil:
		return []string{"", "  Connecting without a password first…"}
	case v.detail != nil:
		lines := m.rowLines()
		return lines[min(v.detail.top, len(lines)):]
	}

	l := v.level()
	if v.input != nil {
		return []string{"", "  " + t.strong.Render("Type a query") + t.muted.Render("   uhoh only reads, so changes are refused"), "",
			"  " + strings.Join(strings.Split(ansi.Hardwrap(oneLine(v.input.text)+"▏", max(1, m.width-4), true), "\n"), "\n  ")}
	}
	if l.loadErr != nil && !l.known {
		lines := []string{""}
		for _, line := range wrap("✗ " + l.loadErr.Error()) {
			lines = append(lines, "  "+oneLine(line))
		}
		return lines
	}
	if !l.known {
		return []string{"", "  " + t.muted.Render("Loading…")}
	}

	lines := m.dataAbove()
	if l.page.Text != "" {
		text := m.textLines(l.page.Text)
		return append(lines, text[min(l.list.top, len(text)):]...)
	}
	return append(lines, m.drawGrid()...)
}

func (m Model) drawForm() []string {
	t, f := m.theme, m.data.form
	lines := []string{""}
	for _, line := range strings.Split(ansi.Wrap(oneLine(f.reason), max(1, m.width-4), ""), "\n") {
		lines = append(lines, "  "+t.health[warning].Render(line))
	}
	lines = append(lines, "")
	for i, name := range f.names {
		value := oneLine(f.fields[i].text)
		if i == passwordField {
			value = strings.Repeat("•", len([]rune(value)))
		}
		bar, style := "  ", t.muted
		if i == f.at {
			bar, style = t.key.Render("▌ "), t.key
			value += "▏"
		}
		lines = append(lines, bar+style.Render(fit(name, 20))+value)
	}
	words := "The password stays in memory and is gone when you quit. It is never saved."
	if m.data.connecting {
		words = "Connecting…"
	}
	return append(lines, "", "  "+t.muted.Render(words))
}

// dataAbove is everything over the table: gauges, problems and small tables.
func (m Model) dataAbove() []string {
	t, l := m.theme, m.data.level()
	var lines []string
	for _, g := range l.page.Gauges {
		line := "  " + fit(g.Name, 14)
		if g.Full >= 0 {
			const size = 24
			style := t.key
			if g.Full >= 0.9 {
				style = t.health[broken]
			} else if g.Full >= 0.75 {
				style = t.health[warning]
			}
			filled := max(0, min(size, int(g.Full*size+0.5)))
			line += style.Render(strings.Repeat("█", filled)) + t.muted.Render(strings.Repeat("░", size-filled)) + fmt.Sprintf(" %3.0f%%  ", g.Full*100)
		}
		line += oneLine(g.Words)
		if len(g.Trend) > 1 {
			most := slices.Max(g.Trend)
			scaled := make([]float64, len(g.Trend))
			for i, v := range g.Trend {
				scaled[i] = v / max(most, 1)
			}
			line += "  " + t.key.Render(sparkline(scaled)) + t.muted.Render(" since you opened")
		}
		lines = append(lines, line)
	}
	if len(l.page.Gauges) > 0 {
		lines = append(lines, "", "  "+t.muted.Render(fmt.Sprintf("NEEDS ATTENTION  %d", len(l.page.Problems))))
		if len(l.page.Problems) == 0 {
			lines = append(lines, "  Nothing")
		}
	}
	for _, p := range l.page.Problems {
		lines = append(lines, "  "+t.health[warning].Render("▲ "+oneLine(p)))
	}
	for _, g := range l.page.Above {
		if len(g.Rows) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "  "+t.muted.Render(g.Title))
		widths := columnWidths(g.Columns, g.Rows[:min(len(g.Rows), aboveRows)], "")
		lines = append(lines, "    "+t.muted.Render(m.gridHeader(g.Columns, widths, 0, -1, "", false)))
		for _, r := range g.Rows[:min(len(g.Rows), aboveRows)] {
			lines = append(lines, m.gridRow(g.Columns, r, widths, 0, -1, false, "-"))
		}
		if n := len(g.Rows) - aboveRows; n > 0 {
			lines = append(lines, "    "+t.muted.Render(fmt.Sprintf("and %d more", n)))
		}
	}
	if l.page.Text != "" && l.page.Note != "" {
		lines = append(lines, "  "+t.muted.Render(oneLine(l.page.Note)), "")
	}
	// The table below needs some room too.
	return lines[:min(len(lines), max(0, m.bodyRows()-6))]
}

// dataRows is how many rows of the table fit on the screen.
func (m Model) dataRows() int {
	if m.data == nil || m.data.session == nil {
		return 1
	}
	above, l := len(m.dataAbove()), m.data.level()
	if l.page.Text != "" {
		return max(1, m.bodyRows()-above)
	}
	return max(1, m.bodyRows()-above-m.gridHead(above)-1) // and the note below
}

// gridHead is the number of lines over the first row.
func (m Model) gridHead(above int) int {
	n := 1
	if above > 0 {
		n++
	}
	if m.data.level().page.Grid.Title != "" {
		n++
	}
	return n
}

func (m Model) drawGrid() []string {
	t, l := m.theme, m.data.level()
	g, height := l.page.Grid, m.dataRows()
	var lines []string
	if len(m.dataAbove()) > 0 {
		lines = append(lines, "")
	}
	if g.Title != "" {
		lines = append(lines, "  "+t.muted.Render(g.Title))
	}
	if len(g.Columns) > 0 {
		empty := "-"
		if l.page.HasStructure && !l.structure || l.query != "" {
			empty = "null" // real data, where no value has a meaning
		}
		top := max(0, min(l.list.top, len(l.rows)-1))
		visible := l.rows[min(top, len(l.rows)):min(len(l.rows), top+height)]
		widths := columnWidths(g.Columns, visible, empty)
		left := firstColumn(widths, l.left, l.column, m.width-4)
		l.left = left // remembered, so the columns don't jump back when you move left
		lines = append(lines, "    "+m.gridHeader(g.Columns, widths, left, l.column, l.sort, l.desc))
		for i, r := range visible {
			lines = append(lines, m.gridRow(g.Columns, r, widths, left, l.column, top+i == l.list.cursor, empty))
		}
	}
	if len(l.rows) == 0 {
		words := "Nothing here"
		if l.find.text != "" {
			words = "Nothing matches “" + oneLine(l.find.text) + "”"
		}
		if len(g.Columns) > 0 {
			lines = append(lines, "  "+words)
		}
	}
	return append(lines, "  "+t.muted.Render(m.dataNote()))
}

func (m Model) dataNote() string {
	v, l := m.data, m.data.level()
	var parts []string
	if l.loadErr != nil {
		parts = append(parts, "✗ "+oneLine(l.loadErr.Error()))
	}
	if len(l.rows) > 0 {
		at := fmt.Sprintf("%s of %s", thousands(int64(l.list.cursor+1)), thousands(int64(len(l.rows))))
		if l.page.More {
			at += " loaded, more below"
		}
		parts = append(parts, at)
	}
	if n := len(l.page.Grid.Columns); n > 1 {
		parts = append(parts, fmt.Sprintf("column %d of %d", l.column+1, n))
	}
	if l.page.Note != "" {
		parts = append(parts, oneLine(l.page.Note))
	}
	if v.connecting {
		parts = append(parts, "connecting…")
	}
	if v.loading && l.page.Refresh == 0 {
		parts = append(parts, "loading…")
	}
	return strings.Join(parts, "   ")
}

func columnWidths(columns []tool.Column, rows []tool.Row, empty string) []int {
	widths := make([]int, len(columns))
	for i, c := range columns {
		widths[i] = ansi.StringWidth(oneLine(c.Name)) + 1 // room for the sort arrow
		for _, r := range rows {
			if i < len(r.Cells) {
				widths[i] = max(widths[i], ansi.StringWidth(cellText(r.Cells[i], c.Kind, empty)))
			}
		}
		if i < len(columns)-1 { // the last one may use what is left
			widths[i] = min(widths[i], maxColumnWidth)
		}
	}
	return widths
}

// firstColumn moves sideways just enough to show the highlighted column.
func firstColumn(widths []int, left, column, room int) int {
	left = max(0, min(left, column))
	for left < column {
		used := 0
		for _, w := range widths[left:column] {
			used += w + 2
		}
		if used+min(widths[column], maxColumnWidth) <= room {
			break
		}
		left++
	}
	return left
}

func (m Model) gridHeader(columns []tool.Column, widths []int, left, current int, sort string, desc bool) string {
	line := ""
	for i := left; i < len(columns); i++ {
		name := oneLine(columns[i].Name)
		if name == sort && sort != "" {
			if desc {
				name += "↓"
			} else {
				name += "↑"
			}
		}
		style := m.theme.muted
		if i == current {
			style = m.theme.key
		}
		line += style.Render(align(name, widths[i], columns[i].Kind)) + "  "
	}
	return line
}

func align(text string, width int, kind tool.Kind) string {
	if kind == tool.Text {
		return fit(text, width)
	}
	text = cut(text, width)
	return strings.Repeat(" ", max(0, width-ansi.StringWidth(text))) + text
}

func (m Model) gridRow(columns []tool.Column, r tool.Row, widths []int, left, current int, selected bool, empty string) string {
	t := m.theme
	sign := cell{t.muted, "  "}
	if r.Warning {
		sign = cell{t.health[warning], "▲ "}
	}
	cells := []cell{sign}
	for i := left; i < len(columns) && i < len(r.Cells); i++ {
		style := t.text
		switch {
		case selected && i == current:
			style = t.key
		case r.Cells[i] == tool.Null:
			style = t.muted
		}
		cells = append(cells, cell{style, align(cellText(r.Cells[i], columns[i].Kind, empty), widths[i], columns[i].Kind) + "  "})
	}
	return m.row(m.width, selected, cells)
}

func cellText(value string, kind tool.Kind, empty string) string {
	if value == tool.Null {
		return empty
	}
	if kind == tool.Text {
		return oneLine(value)
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return oneLine(value)
	}
	switch kind {
	case tool.Count:
		return thousands(int64(n))
	case tool.Bytes:
		return bytesText(n)
	case tool.Seconds:
		return secondsText(n)
	}
	return value
}

func thousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func bytesText(n float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	if i == 0 || n >= 100 {
		return fmt.Sprintf("%.0f %s", n, units[i])
	}
	return fmt.Sprintf("%.1f %s", n, units[i])
}

func secondsText(n float64) string {
	switch {
	case n < 0:
		return "0s"
	case n < 0.0995:
		return fmt.Sprintf("%.1fms", n*1000)
	case n < 1:
		return fmt.Sprintf("%.0fms", n*1000)
	case n < 10:
		return fmt.Sprintf("%.1fs", n)
	}
	d := time.Duration(n) * time.Second
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm%ds", minutes, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

// textLines wraps a long text for the screen.
func (m Model) textLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		for _, part := range strings.Split(ansi.Hardwrap(oneLine(line), max(1, m.width-4), true), "\n") {
			lines = append(lines, "  "+part)
		}
	}
	return lines
}

// rowLines shows one row with a line for each column, so nothing is cut.
func (m Model) rowLines() []string {
	t, l := m.theme, m.data.level()
	if m.data.detail.row >= len(l.rows) {
		return []string{"  This row is gone"}
	}
	longest := 0
	for _, c := range l.page.Grid.Columns {
		longest = max(longest, ansi.StringWidth(oneLine(c.Name)))
	}
	longest = min(longest, 30, max(4, m.width/3))

	lines := []string{"  " + t.muted.Render(fmt.Sprintf("ROW %d of %d", m.data.detail.row+1, len(l.rows))), ""}
	for i, value := range l.rows[m.data.detail.row].Cells {
		c := l.page.Grid.Columns[i]
		style := lipgloss.NewStyle()
		if value == tool.Null {
			style = t.muted
			value = "no value"
		} else if c.Kind == tool.Text {
			value = prettyJSON(value)
		} else {
			value = cellText(value, c.Kind, "")
		}
		name := oneLine(c.Name)
		for _, line := range strings.Split(value, "\n") {
			for _, part := range strings.Split(ansi.Hardwrap(oneLine(line), max(1, m.width-longest-6), true), "\n") {
				lines = append(lines, "  "+t.key.Render(fit(name, longest))+"  "+style.Render(part))
				name = ""
			}
		}
	}
	return lines
}

func prettyJSON(text string) string {
	if !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "[") {
		return text
	}
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") != nil {
		return text
	}
	return out.String()
}

// dataCommand is what to type yourself to see the same.
func (m Model) dataCommand() string {
	v := m.data
	if v.session == nil {
		shell := v.tool().Shell
		if strings.Contains(shell, "%d") {
			shell = fmt.Sprintf(shell, v.db.Port)
		}
		return "$ kubectl exec -it -n " + v.namespace + " " + v.pod + " -- " + shell
	}
	return v.tool().Prompt + oneLine(v.level().page.Command)
}

func (m Model) dataKeys() [][2]string {
	v := m.data
	switch {
	case v.form != nil:
		return [][2]string{{"tab", "next field"}, {"enter", "connect"}, {"esc", "back"}}
	case v.input != nil:
		return [][2]string{{"enter", "run"}, {"ctrl+u", "empty"}, {"esc", "cancel"}}
	case v.session == nil && v.err != nil:
		return [][2]string{{"r", "try again"}, {"c", "type the login"}, {"esc", "back"}, {"q", "quit"}}
	case v.session == nil:
		return [][2]string{{"esc", "back"}, {"q", "quit"}}
	case v.detail != nil:
		return [][2]string{{"↑↓", "scroll"}, {"←→", "previous/next row"}, {"esc", "back"}}
	}
	l := v.level()
	if l.finding {
		keys := [][2]string{{"type", "to find"}, {"esc", "clear"}}
		if l.page.FindOnServer {
			keys = append(keys, [2]string{"enter", "search"})
		}
		return keys
	}
	if l.page.Text != "" {
		return [][2]string{{"↑↓", "scroll"}, {"tab", "next tab"}, {"r", "refresh"}, {"esc", "back"}, {"q", "quit"}}
	}
	keys := [][2]string{{"↑↓←→", "move"}, {"enter", "open"}, {"/", "find"}, {"s", "sort column"}, {"tab", "next tab"}}
	if l.page.HasStructure {
		words := "structure"
		if l.structure {
			words = "rows"
		}
		keys = append(keys, [2]string{"i", words})
	}
	if v.tool().CanQuery {
		keys = append(keys, [2]string{"e", "query"})
	}
	return append(keys, [2]string{"y", "copy"}, [2]string{"r", "refresh"}, [2]string{"esc", "back"})
}
