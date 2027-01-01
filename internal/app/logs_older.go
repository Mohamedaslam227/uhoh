package app

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Kubernetes can't send "the 100 lines before these". It can only start again with
// more old lines. So we read the same log a second time, next to the one on
// screen. Once the new one has caught up, it takes its place, and the lines you
// look at stay where they are.

const (
	settle     = 700 * time.Millisecond // let the first lines arrive before asking for more
	catchUpIn  = 3000                   // look for the newest line among this many
	rateWindow = 10 * time.Second
	freshFor   = 1500 * time.Millisecond // how long a new line is marked
)

// updateOlder runs at every tick.
func (m *Model) updateOlder() tea.Cmd {
	v := m.logs
	if v.save.running {
		return nil // the old lines go away when the new ones take their place
	}
	if v.older != nil {
		return v.swap()
	}
	if v.tail == tails[0] && v.next > 0 && time.Since(v.opened) > settle {
		return m.loadOlder()
	}
	return nil
}

// loadOlder asks for the next, bigger part of the log.
func (m *Model) loadOlder() tea.Cmd {
	v := m.logs
	if v.isApp() || v.allLoaded || v.older != nil || v.next == 0 {
		return nil
	}
	step := slices.Index(tails, v.tail)
	if step+1 >= len(tails) {
		return nil
	}
	older, err := m.stream(tails[step+1])
	if err != nil {
		m.notice = "could not load older lines: " + err.Error()
		return nil
	}
	v.older = older
	return nil
}

// olderAtTop loads more when you scroll up to the first line.
func (m *Model) olderAtTop() tea.Cmd {
	if v := m.logs; m.logTop() > v.first || v.onlyMatches {
		return nil
	}
	return m.loadOlder()
}

// swap shows the log with more old lines, as soon as it has the newest line too.
func (v *logView) swap() tea.Cmd {
	first, next := v.older.store.Bounds()
	newest, err := v.store.Lines(v.next-1, 1)
	if next == 0 || err != nil || len(newest) == 0 {
		return nil
	}
	last, err := v.older.store.Lines(next-1, 1)
	if err != nil || len(last) == 0 || last[0].Time.Before(newest[0].Time) {
		return nil // not yet
	}

	from := max(first, next-catchUpIn)
	lines, err := v.older.store.Lines(from, catchUpIn)
	if err != nil {
		return nil
	}
	at := -1
	for i, line := range slices.Backward(lines) {
		if line == newest[0] {
			at = from + i
			break
		}
	}
	if at < 0 {
		return nil
	}
	moved := at - (v.next - 1)
	if moved <= 0 { // nothing older than what we have
		v.allLoaded = true
		v.older.cancel()
		v.older = nil
		return nil
	}

	v.cancel()
	v.logStream, v.older = *v.older, nil
	v.allLoaded = v.tail < 0
	v.first, v.next = first, next
	v.top += moved
	v.pausedAt += moved
	for i := range v.arrivals {
		v.arrivals[i].next += moved
	}
	match, jump := v.match, v.jump
	search := v.restartSearch()
	if match >= 0 {
		v.match = match + moved
	}
	v.jump = jump
	return tea.Batch(search, v.countAgain())
}

// arrived remembers how fast lines come, so the screen can show it.
func (v *logView) arrived(now time.Time) {
	if v.next == 0 {
		return
	}
	if v.firstSeen.IsZero() {
		v.firstSeen = now
	}
	if now.Sub(v.firstSeen) < settle {
		return // old lines, which all come at once
	}
	v.arrivals = append(v.arrivals, arrival{now, v.next})
	old := 0
	for old < len(v.arrivals)-1 && now.Sub(v.arrivals[old].at) > rateWindow {
		old++
	}
	v.arrivals = slices.Delete(v.arrivals, 0, old)
}

// rate is how many lines came in each second.
func (v *logView) rate() float64 {
	if len(v.arrivals) < 2 {
		return 0
	}
	first, last := v.arrivals[0], v.arrivals[len(v.arrivals)-1]
	return float64(last.next-first.next) / max(1, last.at.Sub(first.at).Seconds())
}

// freshFrom is the first line that is new on screen.
func (v *logView) freshFrom() int {
	if len(v.arrivals) == 0 {
		return v.next
	}
	now := v.arrivals[len(v.arrivals)-1].at
	for _, a := range v.arrivals {
		if now.Sub(a.at) <= freshFor {
			return a.next
		}
	}
	return v.next
}
