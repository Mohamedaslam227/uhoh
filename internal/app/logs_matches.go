package app

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	linesAround = 10 // shown before and after each match
	gap         = -1 // a row between two groups of lines
)

// Only the matches near the screen are used here, so this stays quick with
// millions of them. Each match adds at least one line, so n matches always give
// at least n rows.

// rowsOf lists the line numbers to show for some matches.
func (v *logView) rowsOf(matches []int) []int {
	var rows []int
	for i, s := range nearby(matches, v.around, v.first, v.next) {
		if i > 0 && v.around > 0 {
			rows = append(rows, gap)
		}
		for line := s.from; line < s.to; line++ {
			rows = append(rows, line)
		}
	}
	return rows
}

// rowsFrom returns at least n rows, if there are that many, from a line number on.
func (v *logView) rowsFrom(top, n int) []int {
	i, _ := slices.BinarySearch(v.matches, top-v.around)
	rows := v.rowsOf(v.matches[i:min(len(v.matches), i+n)])
	start := slices.IndexFunc(rows, func(line int) bool { return line >= top })
	if start < 0 {
		return nil
	}
	return rows[start:]
}

// rowsBefore returns at least n rows, if there are that many, before a line number.
func (v *logView) rowsBefore(top, n int) []int {
	i, _ := slices.BinarySearch(v.matches, top+v.around)
	// One more than n, because the last row can be a gap.
	rows := v.rowsOf(v.matches[max(0, i-n-1):i])
	if end := slices.IndexFunc(rows, func(line int) bool { return line >= top }); end >= 0 {
		rows = rows[:end]
	}
	return rows
}

// logRows lists the line numbers on screen.
func (m Model) logRows() []int {
	v, height := m.logs, m.bodyRows()
	if !v.onlyMatches {
		var rows []int
		top := m.logTop()
		if v.wrap && !v.paused {
			top = max(v.first, v.next-height) // logBody keeps the last rows of these
		}
		for line := top; line < min(v.next, top+height); line++ {
			rows = append(rows, line)
		}
		return rows
	}
	if v.paused {
		if rows := v.rowsFrom(v.top, height); len(rows) >= height {
			return rows[:height]
		}
	}
	rows := v.rowsBefore(v.next, height) // the end
	return rows[max(0, len(rows)-height):]
}

// moveLogs scrolls by a number of rows, and holds the view there.
func (m *Model) moveLogs(by int) {
	v := m.logs
	if !v.onlyMatches {
		if by > 0 && m.logAtEnd() {
			v.paused, v.match = false, -1 // you reached the newest line, so follow again
			return
		}
		m.scrollLogs(m.logTop() + by)
		return
	}
	shown := m.logRows()
	at := slices.IndexFunc(shown, func(line int) bool { return line != gap })
	if at < 0 {
		return
	}
	top := shown[at]
	if by < 0 {
		if rows := v.rowsBefore(top, -by); len(rows) > 0 {
			i := max(0, len(rows)+by)
			if rows[i] == gap {
				i-- // a gap is never the first row
			}
			top = rows[i]
		}
	} else if rows := v.rowsFrom(top, by+m.bodyRows()); by < len(rows) {
		if rows[by] == gap {
			by++
		}
		top = rows[by]
	}
	m.scrollLogs(top)
}

// toggleMatches switches between all lines and only the matches.
func (m *Model) toggleMatches() {
	v := m.logs
	switch {
	case v.problems, v.only != nil: // these are always alone, or with the lines around them
		v.around = linesAround - v.around
	case v.query == "":
		m.notice = "press / to find something first"
		return
	default:
		v.onlyMatches, v.around = !v.onlyMatches, linesAround
	}
	if i, ok := slices.BinarySearch(v.matches, v.match); ok {
		m.jumpToMatch(i)
	} else if v.paused {
		m.scrollLogs(v.top)
	}
}

// toggleProblems switches between all lines and only errors and warnings.
func (m *Model) toggleProblems() tea.Cmd {
	v := m.logs
	v.problems, v.only = !v.problems, nil
	v.onlyMatches, v.around = v.problems, 0
	return v.restartSearch()
}

// logAtEnd says if the newest line is on screen.
func (m Model) logAtEnd() bool {
	v := m.logs
	return !v.paused || m.logTop() >= m.lastTop()
}

// grepCommand is what gives the same lines in a normal terminal.
func (v *logView) grepCommand() string {
	if !v.onlyMatches {
		return ""
	}
	if v.only != nil {
		return grepFor(*v.only)
	}
	if v.problems {
		return " | grep -iE 'warn|error|fatal|panic'"
	}
	return " | grep " + v.grepFlags() + " -C 10 -- '" + strings.ReplaceAll(v.query, "'", `'\''`) + "'"
}
