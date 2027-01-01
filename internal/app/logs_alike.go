package app

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/logline"
	"github.com/Mohamedaslam227/uhoh/internal/logstore"
)

const (
	alikeStep = 5_000 // lines to read at a time, so the stream can save in between
	mostKinds = 2_000 // more would fill the memory, and nobody reads them
)

// logKind is what similar lines have in common.
type logKind struct {
	level logline.Level
	text  string // with # for what changes
}

// kindCount says how often a kind of line was there.
type kindCount struct {
	count       int
	first, last time.Time
	example     logstore.Line // the newest one
}

func (c kindCount) plus(other kindCount) kindCount {
	if c.count == 0 {
		return other
	}
	c.count += other.count
	if other.first.Before(c.first) {
		c.first = other.first
	}
	if !other.last.Before(c.last) { // lines of several pods can be a bit out of order
		c.last, c.example = other.last, other.example
	}
	return c
}

// alikeList is the list of similar lines. It counts only while it is open.
type alikeList struct {
	open        bool
	kinds       map[logKind]kindCount
	left        int // lines that are not counted, because there were too many kinds
	countSeq    int // grows when the count starts again
	counting    bool
	counted     int // lines before this one are done
	chosen      logKind
	moved       bool // you chose a line yourself, so stay on it
	newestFirst bool
}

type logCounted struct {
	seq, countSeq int
	kinds         map[logKind]kindCount
	left, next    int
	err           error
}

// kindOf says what kind of line this is.
func kindOf(line string) logKind {
	_, text := splitPod(line)
	level, alike := logline.Alike(text)
	return logKind{level, alike}
}

// readSteps gives the lines to do, a few at a time, and returns where to continue.
// The store is free between two steps, so a slow do never blocks the screen.
func readSteps(store *logstore.Store, from int, do func(number int, line logstore.Line)) (next int, err error) {
	for end := from + findStep; from < end; {
		lines, first, err := store.Read(from, min(alikeStep, end-from))
		if err != nil {
			return from, err
		}
		if len(lines) == 0 {
			break
		}
		for i, line := range lines {
			do(first+i, line)
		}
		from = first + len(lines)
	}
	return from, nil
}

// count looks at the lines that were not counted yet.
func (v *logView) count() tea.Cmd {
	a := &v.alike
	if !a.open || a.counting || v.store == nil || a.counted >= v.next {
		return nil
	}
	a.counting = true
	store, from := v.store, a.counted
	msg := logCounted{seq: v.seq, countSeq: a.countSeq, kinds: map[logKind]kindCount{}}
	return func() tea.Msg {
		msg.next, msg.err = readSteps(store, from, func(_ int, line logstore.Line) {
			kind := kindOf(line.Text)
			if _, known := msg.kinds[kind]; !known && len(msg.kinds) >= mostKinds {
				msg.left++
				return
			}
			line.Text = ansi.Truncate(line.Text, 1000, "…")
			msg.kinds[kind] = msg.kinds[kind].plus(kindCount{1, line.Time, line.Time, line})
		})
		return msg
	}
}

// addCounts takes the answer of count.
func (m *Model) addCounts(msg logCounted) tea.Cmd {
	v := m.logs
	a := &v.alike
	if msg.seq != v.seq || msg.countSeq != a.countSeq {
		return nil
	}
	a.counting = false
	if msg.err != nil {
		m.notice = "could not count: " + msg.err.Error()
		return nil
	}
	if a.counted == 0 || a.kinds == nil { // the old counts stayed on screen until now
		a.kinds, a.left = map[logKind]kindCount{}, 0
	}
	a.left += msg.left
	for kind, c := range msg.kinds {
		if _, known := a.kinds[kind]; !known && len(a.kinds) >= mostKinds {
			a.left += c.count
			continue
		}
		a.kinds[kind] = a.kinds[kind].plus(c)
	}
	a.counted = msg.next
	return v.count() // there can be more
}

// countAgain is needed when the lines got other numbers.
func (v *logView) countAgain() tea.Cmd {
	v.alike.countSeq++
	v.alike.counting, v.alike.counted = false, 0
	return v.count()
}

// sorted puts errors and warnings first, or what is new.
func (a *alikeList) sorted() []logKind {
	rank := func(k logKind) int { return max(0, int(k.level-logline.Info)) }
	return slices.SortedFunc(maps.Keys(a.kinds), func(x, y logKind) int {
		cx, cy := a.kinds[x], a.kinds[y]
		if a.newestFirst {
			return cmp.Or(cy.first.Compare(cx.first), cmp.Compare(rank(y), rank(x)), cmp.Compare(x.text, y.text), cmp.Compare(x.level, y.level))
		}
		return cmp.Or(cmp.Compare(rank(y), rank(x)), cmp.Compare(cy.count, cx.count), cmp.Compare(x.text, y.text), cmp.Compare(x.level, y.level))
	})
}

// at is the place of the chosen kind. Counts change all the time, so we remember
// the kind and not its place.
func (a *alikeList) at(kinds []logKind) int {
	if !a.moved {
		return 0
	}
	return max(0, slices.Index(kinds, a.chosen))
}

// showOnly shows the lines of one kind, or all lines again with nil.
func (v *logView) showOnly(kind *logKind) tea.Cmd {
	v.only, v.problems, v.query = kind, false, ""
	v.onlyMatches, v.around = kind != nil, 0
	v.paused, v.left = false, 0
	return v.restartSearch()
}

func (m *Model) openAlike() tea.Cmd {
	m.logs.alike.open = true
	return m.logs.count()
}

func (m *Model) handleAlikeKey(key string) tea.Cmd {
	v := m.logs
	a := &v.alike
	kinds := a.sorted()
	at := a.at(kinds)
	move := func(to int) {
		if len(kinds) > 0 {
			a.chosen, a.moved = kinds[max(0, min(to, len(kinds)-1))], true
		}
	}
	page := max(1, m.alikeRows())
	switch key {
	case "q":
		return tea.Quit
	case "esc", "s":
		a.open = false
	case "up", "k":
		move(at - 1)
	case "down", "j":
		move(at + 1)
	case "pgup":
		move(at - page)
	case "pgdown":
		move(at + page)
	case "home", "g":
		move(0)
	case "end", "G":
		move(len(kinds) - 1)
	case "t":
		a.newestFirst, a.moved = !a.newestFirst, false
	case "o":
		return m.loadOlder()
	case "enter":
		if len(kinds) == 0 {
			return nil
		}
		move(at)
		a.open = false
		chosen := a.chosen
		return v.showOnly(&chosen)
	}
	return nil
}

const (
	alikeExample = 3  // rows for the newest line, with its heading
	exampleFrom  = 10 // in a lower window, the list needs all rows
)

// alikeRows is how many kinds fit on the screen.
func (m Model) alikeRows() int {
	rows := m.bodyRows() - 1 // the heading
	if m.bodyRows() >= exampleFrom {
		rows -= alikeExample
	}
	return max(1, rows)
}

func (m Model) drawAlike() []string {
	t, v := m.theme, m.logs
	a := &v.alike
	kinds := a.sorted()
	if len(kinds) == 0 {
		return []string{"  " + t.muted.Render("Counting…")}
	}
	stamp := len(v.timeFormat())
	lines := []string{t.muted.Render("  " + fmt.Sprintf("%7s", "TIMES") + "  LEVEL  " + fit("FIRST", stamp) + "  " + fit("LAST", stamp) + "  LINE, WITH # FOR WHAT CHANGES")}
	room := max(1, m.width-27-2*stamp)

	at, height := a.at(kinds), m.alikeRows()
	top := max(0, min(at-height/2, len(kinds)-height))
	for i := top; i < min(len(kinds), top+height); i++ {
		kind, c := kinds[i], a.kinds[kinds[i]]
		bar, text := "  ", t.text
		if i == at {
			bar, text = t.key.Render("▌ "), t.strong
		}
		lines = append(lines, bar+text.Render(fmt.Sprintf("%7s", thousands(int64(c.count))))+"  "+
			m.levelStyle(kind.level).Render(fit(kind.level.String(), 5))+"  "+
			t.muted.Render(c.first.Local().Format(v.timeFormat())+"  "+c.last.Local().Format(v.timeFormat()))+"  "+
			text.Render(cut(kind.text, room)))
	}
	if m.bodyRows() < exampleFrom {
		return lines
	}
	for len(lines) < height+1 {
		lines = append(lines, "")
	}
	pod, newest := splitPod(a.kinds[kinds[at]].example.Text)
	heading := "── Newest of these "
	if pod != "" {
		heading += "· " + pod + " "
	}
	lines = append(lines, t.muted.Render(heading+strings.Repeat("─", max(0, m.width-ansi.StringWidth(heading)))))
	rows := strings.Split(ansi.Wrap(newest, max(1, m.width-4), ""), "\n")
	if len(rows) > alikeExample-1 {
		rows = rows[:alikeExample-1]
		rows[len(rows)-1] = cut(rows[len(rows)-1]+" …", m.width-4)
	}
	for _, row := range rows {
		lines = append(lines, "  "+row)
	}
	return lines
}

// alikeInfo says what was counted.
func (v *logView) alikeInfo() string {
	a := &v.alike
	words := plural(len(a.kinds), "kind") + " of lines"
	if a.newestFirst {
		words += ", newest first"
	}
	if a.left > 0 {
		words += fmt.Sprintf(", %s lines left out: too many kinds", thousands(int64(a.left)))
	}
	if v.next-a.counted > findStep {
		words += ", counting…"
	}
	return words
}

func (m Model) alikeKeys() [][2]string {
	v := m.logs
	keys := [][2]string{{"↑↓", "choose"}, {"enter", "show these lines"}, onOff(v.alike.newestFirst, "t", "newest first", "worst first")}
	if !v.isApp() && !v.allLoaded && v.older == nil {
		keys = append(keys, [2]string{"o", "load older lines"})
	}
	return append(keys, [2]string{"esc", "all lines"}, [2]string{"q", "quit"})
}

var notPlain = regexp.MustCompile(`[^\p{L}\p{N} ]+`)

// grepFor finds lines of one kind in a normal terminal. Quotes and other signs can
// be written differently in the original line, so they match anything.
func grepFor(kind logKind) string {
	return " | grep -E '" + notPlain.ReplaceAllString(kind.text, ".*") + "'"
}

func (m Model) levelStyle(level logline.Level) lipgloss.Style {
	t := m.theme
	switch level {
	case logline.Error:
		return t.health[broken]
	case logline.Warn:
		return t.health[warning]
	case logline.Info:
		return t.key.Bold(false)
	case logline.Debug:
		return t.muted
	}
	return t.text
}
