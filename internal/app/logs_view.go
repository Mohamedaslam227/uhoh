package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/logline"
	"github.com/Mohamedaslam227/uhoh/internal/logstore"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// logTextWidth is the room for the text of a line.
func (m Model) logTextWidth() int { return max(1, m.width-2-len(m.logs.timeFormat())-2) }

func (v *logView) timeFormat() string {
	if v.dated {
		return "Jan 02 15:04:05"
	}
	return time.TimeOnly
}

func (m Model) drawLogs() string {
	t := m.theme
	lines := m.withLogo(func(m Model, _ bool) [2]string { return [2]string{m.logHeadline(), m.logInfo()} })
	lines = append(lines, t.muted.Render(strings.Repeat("─", m.width)))
	body := m.logBody()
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

// logHeadline says whose log this is, and whether you see the newest lines.
func (m Model) logHeadline() string {
	t, v := m.theme, m.logs
	path := t.muted.Render(shortName(m.opts.Cluster)+" › "+v.namespace+" › ") + t.strong.Render(v.pod)
	if v.isApp() {
		path += t.muted.Render(" › ") + t.key.Render("all pods of this "+v.app.Singular)
	}
	if len(v.containers) > 0 {
		path += t.muted.Render(" › ") + t.key.Render(v.containers[v.container])
	}
	if len(v.containers) > 1 {
		path += t.muted.Render(fmt.Sprintf(" (%d of %d)", v.container+1, len(v.containers)))
	}

	right := ""
	switch {
	case v.store == nil:
	case v.paused:
		right = t.health[warning].Render("‖ paused") + t.muted.Render(" · "+plural(max(0, v.next-v.pausedAt), "new line"))
	case v.previous:
		right = t.health[warning].Render("↶ before the last restart")
	default:
		right = t.muted.Render(v.paceWords(time.Now())+"  ") + t.health[healthy].Render("● live")
		if v.feed.isLost(v.isApp()) {
			right = t.health[changing].Render("◌ no stream")
		}
	}
	right = " " + right + "  "
	return fit("  "+t.badge.Render(" logs ")+"  "+path, m.width-ansi.StringWidth(right)) + right
}

// logInfo shows the find text, a problem with the stream, or how much is saved.
func (m Model) logInfo() string {
	t, v := m.theme, m.logs
	if v.save.asking {
		return m.saveInfo()
	}
	var parts []string
	if v.alike.open {
		parts = append(parts, t.key.Render("similar lines")+" "+t.muted.Render(v.alikeInfo()))
	} else if v.only != nil {
		parts = append(parts, t.key.Render("only lines like “"+cut(v.only.text, max(20, m.width/3))+"”")+" "+t.muted.Render(v.matchCount()))
	}
	if v.problems && v.query == "" && !v.typing && !v.alike.open {
		parts = append(parts, t.key.Render("only errors and warnings")+" "+t.muted.Render(v.matchCount()))
	}
	if (v.typing || v.query != "") && !v.alike.open {
		text := "/" + v.query
		if v.regex {
			text = "regex " + text
		}
		if v.typing {
			text += "▏"
		}
		count := t.muted.Render(v.matchCount())
		if v.findErr != nil {
			count = t.health[warning].Render("! " + v.findErr.Error())
		}
		parts = append(parts, t.key.Render(text)+" "+count)
	}
	if v.store == nil {
		return "  " + strings.Join(parts, "   ")
	}
	if text, problem := v.feed.status(); text != "" {
		style := t.muted
		if problem {
			style = t.health[warning]
		}
		parts = append(parts, style.Render(strings.ReplaceAll(text, "\n", " ")))
	}
	if v.next == 0 {
		return "  " + strings.Join(parts, "   ")
	}
	showCounts := !v.problems && v.only == nil && !v.alike.open // those show their own
	counts := v.feed.counts()
	if n := counts[logline.Error]; n > 0 && showCounts {
		parts = append(parts, t.health[broken].Render(plural(n, "error")))
	}
	if n := counts[logline.Warn]; n > 0 && showCounts {
		parts = append(parts, t.health[warning].Render(plural(n, "warning")))
	}
	saved := plural(v.next-v.first, "line")
	switch {
	case v.first > 0:
		saved += ", the oldest " + fmt.Sprint(v.first) + " dropped"
	case v.isApp():
	case v.older != nil:
		saved += ", loading older ones…"
	case v.allLoaded:
		saved += ", that is all Kubernetes has"
	case v.tail != tails[0]:
		saved += ", home loads older ones"
	}
	if v.left > 0 {
		saved += fmt.Sprintf("   → moved %d", v.left)
	}
	return "  " + strings.Join(append(parts, t.muted.Render(saved)), "   ")
}

func (v *logView) matchCount() string {
	total := len(v.matches)
	words := plural(total, "matching line")
	if (v.problems || v.only != nil) && v.query == "" {
		words = plural(total, "line")
	}
	if i, ok := slices.BinarySearch(v.matches, v.match); ok {
		words = fmt.Sprintf("match %d of %d", i+1, total)
	}
	if !v.isFiltering() {
		words = ""
	} else if v.searching && v.searched == 0 {
		words = "searching…" // 0 would be a guess
	} else if v.next-v.searched > findStep {
		words += ", searching…"
	}
	if v.onlyMatches && v.around > 0 {
		words += fmt.Sprintf(", with %d lines around each", v.around)
	}
	return words
}

func (m Model) logBody() []string {
	t, v := m.theme, m.logs
	switch {
	case v.err != nil:
		return strings.Split(ansi.Wrap("  ✗ "+v.err.Error(), max(1, m.width-2), ""), "\n")
	case v.store == nil:
		return []string{"  " + t.muted.Render("Opening…")}
	case v.next == v.first:
		return []string{"  " + t.muted.Render("Reading the last lines… If this stays empty, the container has not written anything yet.")}
	}
	if v.alike.open {
		return m.drawAlike()
	}
	rows := m.logRows()
	if len(rows) == 0 {
		return []string{"  " + t.muted.Render("No matches to show yet")}
	}
	lines := make([]string, 0, len(rows))
	for i := 0; i < len(rows); {
		if rows[i] == gap {
			lines = append(lines, "  "+t.muted.Render("┈┈┈┈┈┈┈┈"))
			i++
			continue
		}
		// Read lines that follow each other in one go.
		n := 1
		for i+n < len(rows) && rows[i+n] == rows[i]+n {
			n++
		}
		saved, err := v.store.Lines(rows[i], n)
		if err != nil {
			return []string{"  ✗ " + err.Error()}
		}
		for j, line := range saved {
			lines = append(lines, m.logLine(rows[i]+j, line)...)
		}
		i += n
	}
	if height := m.bodyRows(); len(lines) > height && !v.paused {
		lines = lines[len(lines)-height:] // wrapped lines take more rows, and the newest matter
	}
	return lines
}

// logLine is one line of the log, which takes more rows when it is wrapped.
func (m Model) logLine(number int, line logstore.Line) []string {
	t, v := m.theme, m.logs
	bar := "  "
	switch {
	case number == v.match:
		bar = t.key.Render("▌ ")
	case !v.paused && number >= v.freshFrom():
		bar = t.health[healthy].Render("▎ ") // it just arrived
	}
	_, isMatch := slices.BinarySearch(v.matches, number)
	text := m.logText(line, v.onlyMatches && !isMatch) // quiet, so the matches stand out
	start := bar + t.muted.Render(line.Time.Local().Format(v.timeFormat())) + "  "
	if !v.wrap {
		return []string{start + ansi.Cut(text, v.left, v.left+m.logTextWidth())}
	}
	rows := strings.Split(ansi.Wrap(text, m.logTextWidth(), ""), "\n")
	for i := range rows {
		if i == 0 {
			rows[i] = start + rows[i]
		} else {
			rows[i] = strings.Repeat(" ", ansi.StringWidth(start)) + rows[i]
		}
	}
	return rows
}

const podWidth = 16

// logText is a line in colour: the pod, the level, the message, and the rest.
func (m Model) logText(line logstore.Line, quiet bool) string {
	t, v := m.theme, m.logs
	pod, text := splitPod(line.Text)
	start := ""
	if pod != "" {
		sum := 0
		for _, letter := range pod {
			sum = sum*31 + int(letter)
		}
		start = t.names[uint(sum)%uint(len(t.names))].Render(fit(pod, podWidth)) + "  "
	}
	find := v.find
	if !find.in(text) {
		find = finder{} // ^ could still fit a part of the line
	}
	if v.raw {
		if quiet {
			return start + t.muted.Render(text)
		}
		return start + m.colourLog(text, t.text, find)
	}

	parsed := logline.Parse(text)
	if !find.isEmpty() && !find.in(parsed.Message) && !find.in(parsed.Rest) && find.in(text) {
		return start + m.colourLog(text, t.text, find) // what you look for is in a part we would hide
	}
	style := m.levelStyle(parsed.Level)
	if v.feed != nil && v.feed.hasLevels() {
		start += style.Render(fit(parsed.Level.String(), 5)) + " "
	}
	message := t.text
	if parsed.Level == logline.Error || parsed.Level == logline.Debug {
		message = style
	}
	if quiet {
		message = t.muted
	}
	if parsed.Message != "" {
		start += m.colourLog(parsed.Message, message, find) + "  "
	}
	return start + m.colourLog(parsed.Rest, t.muted, find)
}

func (f *logFeed) hasLevels() bool {
	counts := f.counts()
	return counts[logline.Debug]+counts[logline.Info]+counts[logline.Warn]+counts[logline.Error] > 0
}

// colourLog marks what you search for, and gives the rest one style.
func (m Model) colourLog(text string, style lipgloss.Style, find finder) string {
	line, done := "", 0
	for _, place := range find.places(text) {
		line += style.Render(text[done:place[0]]) + m.theme.match.Render(text[place[0]:place[1]])
		done = place[1]
	}
	return line + style.Render(text[done:])
}

// paceWords is how fast lines come. A pod can write nothing for days, which would
// look like a broken page if we didn't say so.
func (v *logView) paceWords(now time.Time) string {
	if rate := v.rate(); rate > 0 || v.newest.IsZero() || now.Sub(v.newest) < rateWindow {
		return rateWords(rate)
	}
	return "nothing written for " + kubernetes.Age(v.newest, now)
}

func rateWords(rate float64) string {
	switch {
	case rate <= 0:
		return "quiet"
	case rate < 1:
		return "less than 1 line a second"
	}
	return plural(int(rate+0.5), "line") + " a second"
}

func (m Model) logCommand() string {
	v := m.logs
	if v.isApp() {
		return fmt.Sprintf("kubectl logs -f %s/%s -n %s --all-pods --prefix --tail=%d", v.app.Singular, v.pod, v.namespace, max(v.tail, tails[0]))
	}
	follow, tail := " -f", ""
	if v.previous {
		follow = " --previous"
	}
	if v.tail >= 0 {
		tail = fmt.Sprintf(" --tail=%d", max(v.tail, tails[0]))
	}
	command := "kubectl logs" + follow + " " + v.pod + " -n " + v.namespace
	if len(v.containers) > 0 {
		command += " -c " + v.containers[v.container]
	}
	return command + tail
}

// onOff names what a key does next.
func onOff(on bool, key, turnOn, turnOff string) [2]string {
	if on {
		return [2]string{key, turnOff}
	}
	return [2]string{key, turnOn}
}

func (m Model) logKeys() [][2]string {
	v := m.logs
	if v.save.asking {
		return [][2]string{{"type", "where to save"}, {"enter", "save"}, {"ctrl+u", "clear"}, {"esc", "cancel"}}
	}
	if v.typing {
		return [][2]string{{"type", "to find"}, {"enter", "newest match"}, onOff(v.regex, "ctrl+r", "use a regex", "plain text"), {"esc", "clear"}}
	}
	if v.store == nil {
		return [][2]string{{"esc", "back"}, {"q", "quit"}}
	}
	if v.alike.open {
		return m.alikeKeys()
	}
	keys := [][2]string{{"↑↓", "scroll"}, {"/", "find"}}
	if v.query != "" {
		keys = append(keys, [2]string{"n", "older match"}, [2]string{"N", "newer match"})
		if v.onlyMatches {
			keys = append(keys, [2]string{"tab", "all lines"})
		} else {
			keys = append(keys, [2]string{"tab", "only matches"})
		}
	}
	if v.paused {
		keys = append(keys, [2]string{"end", "live"})
	}
	keys = append(keys, onOff(v.problems, "e", "only errors", "all lines"), [2]string{"s", "similar"}, [2]string{"S", "save"})
	if v.query != "" {
		keys = append(keys, [2]string{"esc", "clear"})
	} else {
		keys = append(keys, [2]string{"esc", "back"}, [2]string{"q", "quit"})
	}
	// A narrow window cuts the line off, so what you need least comes last.
	keys = append(keys, onOff(v.wrap, "w", "whole lines", "one row each"), onOff(v.raw, "v", "original", "readable"))
	if len(v.containers) > 1 {
		keys = append(keys, [2]string{"x", "next container"})
	}
	if !v.isApp() {
		keys = append(keys, onOff(v.previous, "p", "before restart", "now"))
	}
	if !v.wrap {
		keys = append(keys, [2]string{"←→", "sideways"})
	}
	return keys
}
