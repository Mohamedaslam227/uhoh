package app

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/hide"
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

	// Only for a page that you can save.
	text   string
	file   string // the name to suggest
	asking bool
	path   textInput
}

type paperSaved struct {
	seq  int
	path string
	err  error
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
	info := "  " + t.muted.Render(oneLine(p.note))
	if p.asking {
		info = m.pathQuestion("save to ", p.path.text, m.width)
	}
	lines := []string{
		fit("  "+t.badge.Render(" "+p.badge+" ")+"  "+t.strong.Render(oneLine(p.title)), m.width-ansi.StringWidth(right)) + right,
		info,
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
	if p.asking {
		return m.handlePaperPath(msg)
	}
	move := func(to int) { p.top = max(0, min(to, len(m.paperLines())-m.bodyRows())) }
	switch msg.String() {
	case "q":
		return tea.Quit
	case "esc":
		m.paper = nil
	case "S":
		if p.text != "" {
			p.asking, p.path = true, textInput{suggestPath(p.file)}
		}
	case "y":
		if p.text != "" {
			m.notice = "copied. If your terminal doesn't allow that, save it with S"
			return tea.SetClipboard(p.text)
		}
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
	if m.paper.asking {
		return [][2]string{{"type", "where to save"}, {"enter", "save"}, {"ctrl+u", "clear"}, {"esc", "cancel"}}
	}
	if m.paper.text != "" {
		keys = append(keys, [2]string{"S", "save"}, [2]string{"y", "copy"})
	}
	return append(keys, [2]string{"esc", "back"}, [2]string{"q", "quit"})
}

func (m *Model) handlePaperPath(msg tea.KeyPressMsg) tea.Cmd {
	p := m.paper
	switch msg.String() {
	case "esc":
		p.asking = false
	case "enter":
		path := fullPath(strings.TrimSpace(p.path.text))
		if path == "" {
			m.notice = "type a file name first"
			return nil
		}
		text, seq := p.text, p.seq
		return func() tea.Msg { return paperSaved{seq, path, writeNew(path, text)} }
	default:
		p.path.key(msg)
	}
	return nil
}

func (m *Model) savedPaper(msg paperSaved) {
	if msg.err != nil {
		m.notice = "could not save: " + oneLine(msg.err.Error())
		return
	}
	if p := m.paper; p != nil && p.seq == msg.seq {
		p.asking = false
	}
	m.notice = "done: saved to " + shortPath(msg.path)
}

// writeNew never writes over a file that is there.
func writeNew(path, text string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // only this user can read it
	if errors.Is(err, fs.ErrExist) {
		return errors.New("this file is already there: choose another name")
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(path) // half a report helps nobody
	}
	return err
}

// markdownLines draws Markdown as it is, only with some colour.
func (m Model) markdownLines(text string, width int) []string {
	t := m.theme
	var lines []string
	for line := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		style := t.text
		switch {
		case strings.HasPrefix(line, "#"):
			style = t.key
		case strings.HasPrefix(line, "|---"), strings.HasPrefix(line, "| | |"), strings.HasPrefix(line, "```"):
			style = t.muted
		}
		for _, part := range strings.Split(ansi.Wrap(oneLine(line), width, ""), "\n") {
			parts := strings.Split(part, hide.Mark)
			for i := range parts {
				parts[i] = style.Render(parts[i])
			}
			lines = append(lines, strings.Join(parts, t.health[warning].Render(hide.Mark)))
		}
	}
	return lines
}
