package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// paper is a page that you only read. It covers the whole screen in every layout.
type paper struct {
	seq     int
	badge   string // what kind of page it is
	title   string
	note    string
	command string // for the command line at the bottom
	lines   func(m Model, width int) []string
	top     int
}

func (m *Model) openPaper(p paper) *paper {
	m.paperSeq++
	p.seq = m.paperSeq
	m.paper = &p
	return &p
}

func (m Model) paperLines() []string { return m.paper.lines(m, max(1, m.width-4)) }

func (m Model) drawPaper() string {
	t, p := m.theme, m.paper
	right := " " + t.muted.Render("cluster ") + t.strong.Render(shortName(m.opts.Cluster)) + "  "
	lines := []string{
		fit("  "+t.badge.Render(" "+p.badge+" ")+"  "+t.strong.Render(oneLine(p.title)), m.width-ansi.StringWidth(right)) + right,
		"  " + t.muted.Render(oneLine(p.note)),
		t.muted.Render(strings.Repeat("─", m.width)),
	}
	body := m.paperLines()
	body = body[max(0, min(p.top, len(body)-m.bodyRows())):]
	for i := range m.bodyRows() {
		line := ""
		if i < len(body) {
			line = "  " + body[i]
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

func (m *Model) handlePaperKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.paper
	move := func(to int) { p.top = max(0, min(to, len(m.paperLines())-m.bodyRows())) }
	switch msg.String() {
	case "q":
		return tea.Quit
	case "esc":
		m.paper = nil
	case "up", "k":
		move(p.top - 1)
	case "down", "j":
		move(p.top + 1)
	case "pgup":
		move(p.top - m.bodyRows())
	case "pgdown", "space":
		move(p.top + m.bodyRows())
	case "home", "g":
		move(0)
	case "end", "G":
		move(len(m.paperLines()))
	}
	return nil
}

func (m Model) paperKeys() [][2]string {
	var keys [][2]string
	if len(m.paperLines()) > m.bodyRows() {
		keys = append(keys, [2]string{"↑↓", "scroll"})
	}
	return append(keys, [2]string{"esc", "back"}, [2]string{"q", "quit"})
}
