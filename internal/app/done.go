package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/history"
)

// History keeps what you did with uhoh.
type History interface {
	Add(history.Entry) error
	Load() ([]history.Entry, error)
	Where() string
}

// remember writes down what was done. It runs in the background.
func (m Model) remember(namespace, what, command string) func(failed bool) error {
	keep, cluster := m.opts.History, m.opts.Cluster
	return func(failed bool) error {
		if keep == nil {
			return nil
		}
		return keep.Add(history.Entry{Time: time.Now(), Cluster: cluster, Namespace: namespace, What: what, Command: command + " --context " + cluster, Failed: failed})
	}
}

type historyLoaded struct {
	seq     int
	entries []history.Entry
	err     error
}

// openHistory shows what was done with uhoh, in all clusters.
func (m *Model) openHistory() tea.Cmd {
	keep := m.opts.History
	if keep == nil {
		m.notice = "uhoh could not find a place to keep its history"
		return nil
	}
	p := m.openPaper(paper{badge: "history", title: "What you did with uhoh", note: "kept in " + shortPath(keep.Where()) + ", only on this computer",
		lines: func(m Model, _ int) []string { return []string{"", m.theme.muted.Render("Reading…")} }})
	seq := p.seq
	return func() tea.Msg {
		entries, err := keep.Load()
		return historyLoaded{seq, entries, err}
	}
}

func (m *Model) showHistory(msg historyLoaded) {
	p := m.paper
	if p == nil || p.seq != msg.seq {
		return
	}
	p.lines = func(m Model, width int) []string { return m.historyLines(msg, width) }
}

func (m Model) historyLines(msg historyLoaded, width int) []string {
	t := m.theme
	switch {
	case msg.err != nil:
		return []string{"", "✗ " + oneLine(msg.err.Error())}
	case len(msg.entries) == 0:
		return []string{"", "Nothing yet. Every restart, edit, delete and shell will be listed here."}
	}
	clusters := 0
	for _, e := range msg.entries {
		clusters = max(clusters, ansi.StringWidth(shortName(e.Cluster)))
	}
	clusters = min(clusters, 24)
	var lines []string
	day := ""
	for _, e := range msg.entries {
		if d := e.Time.Local().Format("Monday, January 2 2006"); d != day {
			if day = d; len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, t.muted.Render(ruled(strings.ToUpper(d), width)))
		}
		sign := t.health[healthy].Render("✓")
		failed := ""
		if e.Failed {
			sign, failed = t.health[broken].Render("✗"), t.health[broken].Render("  failed")
		}
		where := ""
		if e.Namespace != "" {
			where = t.muted.Render("  in " + oneLine(e.Namespace))
		}
		start := fmt.Sprintf("%s %s  ", sign, t.muted.Render(e.Time.Local().Format("15:04"))+"  "+t.key.Render(fit(oneLine(shortName(e.Cluster)), clusters)))
		lines = append(lines, cut(start+t.strong.Render(oneLine(e.What))+where+failed, width),
			cut(strings.Repeat(" ", ansi.StringWidth(start))+t.muted.Render("$ "+oneLine(e.Command)), width))
	}
	return lines
}
