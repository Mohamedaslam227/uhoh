package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/logline"
	"github.com/Mohamedaslam227/uhoh/internal/logstore"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	logRefresh = 200 * time.Millisecond // redraw at most 5 times a second
	firstCheck = 20 * time.Millisecond  // until there is something to show
	findStep   = 50_000                 // lines to search at a time
	sideStep   = 20
)

// logView is the log page. It covers the whole screen in both themes.
type logView struct {
	seq            int // grows with each stream, so late answers are ignored
	namespace, pod string
	app            kubernetes.Resource // set when the page shows all pods of an app, which pod then names
	containers     []string
	container      int
	err            error // the page could not open

	logStream            // what is on screen
	older     *logStream // the same log with more old lines, still loading
	allLoaded bool       // Kubernetes has no older lines
	previous  bool       // the log from before the last restart

	raw, wrap bool // how to show a line
	arrivals  []arrival

	first, next int       // which lines are saved, as of the last tick
	newest      time.Time // when the last line was written
	opened      time.Time
	firstSeen   time.Time // when the first lines were there
	dated       bool      // some lines are not from today, so show the date too
	paused      bool
	top         int // the first line on screen, while paused
	pausedAt    int // next when we paused, to count the new lines
	left        int // how far we scrolled sideways

	typing    bool
	query     string
	regex     bool // the query is a regular expression
	find      finder
	findErr   error // the expression is wrong, or not finished yet
	findSeq   int   // grows with each new find text
	searching bool
	searched  int   // lines before this one are done
	matches   []int // line numbers, oldest first
	match     int   // the line we jumped to, or -1
	jump      bool  // go to the newest match when the search is done

	onlyMatches bool     // hide lines that are not near a match
	around      int      // how many lines near a match are shown too
	problems    bool     // errors and warnings are the matches
	only        *logKind // these similar lines are the matches

	alike alikeList
	save  logSave
}

// logStream is one connection and the lines it saved.
type logStream struct {
	cancel context.CancelFunc // stops the stream and deletes the saved lines
	store  *logstore.Store
	feed   *logFeed
	tail   int
}

// arrival says how many lines there were at some moment.
type arrival struct {
	at   time.Time
	next int
}

// tails are how many old lines we ask for, one step after the other. The first is
// small, so the page opens at once. Asking for all may take a minute.
var tails = []int{100, 2000, 20_000, -1}

func (v *logView) isApp() bool { return v.app.Name != "" }

// stop ends everything the page has running.
func (v *logView) stop() {
	v.cancel()
	if v.older != nil {
		v.older.cancel()
	}
}

// logFeed is what the stream tells the screen. The stream runs in its own
// goroutine, so both sides take the lock.
type logFeed struct {
	mu       sync.Mutex
	problems map[string]string // what is wrong, by pod
	note     string
	saveErr  error
	levels   [logline.Error + 1]int // how many lines of each level
}

func (f *logFeed) setStatus(pod, text string, problem bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.problems == nil {
		f.problems = map[string]string{}
	}
	delete(f.problems, pod)
	f.note = ""
	if problem {
		f.problems[pod] = text
	} else {
		f.note = text
	}
}

func (f *logFeed) save(store *logstore.Store, line logstore.Line) {
	err := store.Add(line)
	_, text := splitPod(line.Text)
	level := logline.LevelOf(text)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveErr = err
	f.levels[level]++
}

func (f *logFeed) counts() [logline.Error + 1]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.levels
}

// isLost is true when no lines can come. One pod of an app with a problem does not
// stop the others.
func (f *logFeed) isLost(isApp bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, all := f.problems[""]
	return f.saveErr != nil || all || !isApp && len(f.problems) > 0
}

func (f *logFeed) status() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr.Error(), true
	}
	for _, pod := range slices.Sorted(maps.Keys(f.problems)) {
		text := f.problems[pod]
		if pod != "" {
			text = pod + ": " + text
		}
		return text, true
	}
	return f.note, false
}

type (
	logOpened struct {
		seq        int
		containers []string
		err        error
	}
	logTick  struct{ seq int }
	logFound struct {
		seq, findSeq int
		matches      []int
		next         int
		err          error
	}
)

// openLogs opens the page. We usually know the containers already. Asking the
// cluster again would only cost time.
func (m *Model) openLogs(namespace, pod string) tea.Cmd {
	m.logSeq++
	seq, ctx, source := m.logSeq, m.ctx, m.source
	m.logs = &logView{seq: seq, namespace: namespace, pod: pod, match: -1, logStream: logStream{cancel: func() {}}}
	if p, ok := m.podAt(kubernetes.Row{Namespace: namespace, Name: pod}); ok && p.Containers != "" {
		m.logs.containers = p.ContainerNames()
		return m.startStream(0)
	}
	return func() tea.Msg {
		containers, err := source.Containers(ctx, namespace, pod)
		if err == nil && len(containers) == 0 {
			err = fmt.Errorf("pod %s has no containers", pod)
		}
		return logOpened{seq, containers, err}
	}
}

// openPodLogs opens the logs of what you are on: a pod, or something that has pods.
func (m *Model) openPodLogs() tea.Cmd {
	t, ok := m.chosen()
	switch {
	case !ok:
		return nil
	case t.resource.HasPods():
		return m.openAppLogs(t.resource, t.namespace, t.name)
	case t.resource != kubernetes.Pods:
		m.notice = "these have no logs: open a pod, a Deployment or a Service and press l there"
		return nil
	}
	return m.openLogs(t.namespace, t.name)
}

// startStream follows one container, starting with an empty store.
func (m *Model) startStream(container int) tea.Cmd {
	old := m.logs
	old.stop()
	m.logSeq++
	v := &logView{
		seq: m.logSeq, namespace: old.namespace, pod: old.pod, app: old.app, previous: old.previous,
		containers: old.containers, container: container, match: -1, opened: time.Now(),
		raw: old.raw, wrap: old.wrap, regex: old.regex, logStream: logStream{cancel: func() {}},
	}
	m.logs = v
	stream, err := m.stream(tails[0])
	if err != nil {
		v.err = err
		return nil
	}
	v.logStream = *stream
	return nextLogTick(v.seq, firstCheck)
}

// stream starts reading what the page shows, into a store of its own.
func (m *Model) stream(tail int) (*logStream, error) {
	store, err := logstore.Open()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	v, source, feed := m.logs, m.source, &logFeed{}
	var read func()
	if !v.isApp() {
		q := kubernetes.LogQuery{Namespace: v.namespace, Pod: v.pod, Container: v.containers[v.container], Tail: tail, Previous: v.previous}
		read = func() {
			source.StreamLogs(ctx, q, kubernetes.LogOutput{
				Line:   func(when time.Time, text string) { feed.save(store, logstore.Line{Time: when, Text: text}) },
				Status: func(text string, problem bool) { feed.setStatus("", text, problem) },
			})
		}
	} else {
		read = m.appReader(ctx, store, feed, tail)
	}
	go func() {
		read()
		// The stream can end by itself, but you may still be reading.
		<-ctx.Done()
		store.Close()
	}()
	return &logStream{cancel, store, feed, tail}, nil
}

func nextLogTick(seq int, wait time.Duration) tea.Cmd {
	return tea.Tick(wait, func(time.Time) tea.Msg { return logTick{seq} })
}

// updateLogs handles the messages of the log page.
func (m *Model) updateLogs(msg tea.Msg) tea.Cmd {
	v := m.logs
	if v == nil {
		return nil
	}
	switch msg := msg.(type) {
	case logOpened:
		if msg.seq != v.seq {
			return nil
		}
		if v.err = msg.err; v.err != nil {
			return nil
		}
		v.containers = msg.containers
		return m.startStream(0)
	case logTick:
		if msg.seq != v.seq {
			return nil
		}
		v.first, v.next = v.store.Bounds()
		// The oldest lines may be gone, and their matches with them.
		gone, _ := slices.BinarySearch(v.matches, v.first)
		v.matches = v.matches[gone:]
		loading := m.updateOlder()
		if lines, err := v.store.Lines(v.next-1, 1); err == nil && len(lines) == 1 {
			v.newest = lines[0].Time
		}
		v.arrived(time.Now())
		if v.next == 0 && time.Since(v.opened) < 5*time.Second {
			return nextLogTick(v.seq, firstCheck)
		}
		if !v.dated && v.first == 0 { // the first line is the oldest
			lines, err := v.store.Lines(0, 1)
			v.dated = err == nil && len(lines) == 1 && !sameDay(lines[0].Time, time.Now())
		}
		return tea.Batch(nextLogTick(v.seq, logRefresh), loading, v.search(), v.count())
	case logSaved:
		m.savedLog(msg)
	case logCounted:
		return m.addCounts(msg)
	case logFound:
		if msg.seq != v.seq || msg.findSeq != v.findSeq {
			return nil
		}
		v.searching = false
		if msg.err != nil {
			m.notice = "could not search: " + msg.err.Error()
			return nil
		}
		fullStep := msg.next-v.searched >= findStep
		v.searched = msg.next
		v.next = max(v.next, msg.next) // the search can be ahead of the last tick
		v.matches = append(v.matches, msg.matches...)
		if fullStep {
			return v.search() // there is more, so don't wait for the next tick
		}
		if v.jump {
			v.jump = false
			m.jumpToMatch(len(v.matches) - 1)
		}
	}
	return nil
}

func sameDay(a, b time.Time) bool {
	return a.Local().Format(time.DateOnly) == b.Local().Format(time.DateOnly)
}

// search looks through the lines that were not searched yet, one step at a time.
func (v *logView) search() tea.Cmd {
	if !v.isFiltering() || v.searching || v.store == nil || v.findErr != nil {
		return nil
	}
	if v.searched >= v.next && !v.jump {
		return nil
	}
	v.searching = true
	store, find, text, from, problems, only := v.store, v.find, logstore.Fold(v.query), v.searched, v.problems, v.only
	msg := logFound{seq: v.seq, findSeq: v.findSeq}
	return func() tea.Msg {
		// An expression can be slow, so it must not hold the store for long.
		if only != nil || find.re != nil {
			msg.next, msg.err = readSteps(store, from, func(number int, line logstore.Line) {
				if problems {
					if _, body := splitPod(line.Text); logline.LevelOf(body) < logline.Warn {
						return
					}
				}
				if find.inLine(line.Text) && (only == nil || kindOf(line.Text) == *only) {
					msg.matches = append(msg.matches, number)
				}
			})
			return msg
		}
		if !problems {
			msg.matches, msg.next, msg.err = store.Find(text, from, findStep)
			return msg
		}
		msg.matches, msg.next, msg.err = store.Match(from, findStep, func(body []byte) bool {
			_, line := splitPod(string(body))
			return logline.LevelOf(line) >= logline.Warn && find.in(line)
		})
		return msg
	}
}

func (v *logView) setQuery(query string) tea.Cmd {
	v.query = query
	v.onlyMatches = v.onlyMatches && v.isFiltering()
	return v.restartSearch()
}

func (v *logView) isFiltering() bool { return v.query != "" || v.problems || v.only != nil }

func (v *logView) restartSearch() tea.Cmd {
	v.findSeq++
	v.find, v.findErr = newFinder(v.query, v.regex)
	v.searching, v.searched, v.matches, v.match, v.jump = false, 0, nil, -1, false
	return v.search()
}

// jumpToMatch shows a match in the middle of the screen, and holds the view.
func (m *Model) jumpToMatch(i int) {
	v := m.logs
	if len(v.matches) == 0 {
		m.notice = "nothing matches yet"
		return
	}
	if i < 0 || i >= len(v.matches) {
		m.notice = "no older match"
		if i > 0 {
			m.notice = "no newer match"
		}
		return
	}
	v.match = v.matches[i]
	v.next = max(v.next, v.match+1)
	m.scrollLogs(v.match - m.bodyRows()/2)

	// On a long line, also move sideways until the match is visible.
	lines, err := v.store.Lines(v.match, 1)
	if err != nil || len(lines) == 0 || v.wrap {
		return
	}
	text := ansi.Strip(m.logText(lines[0], false))
	places := v.find.places(text)
	if len(places) == 0 {
		return
	}
	start, end, room := ansi.StringWidth(text[:places[0][0]]), ansi.StringWidth(text[:places[0][1]]), m.logTextWidth()
	if start < v.left || end > v.left+room {
		v.left = max(0, start-room/3)
	}
}

// lastTop is the first line on screen when you are at the end.
func (m Model) lastTop() int {
	v := m.logs
	if v.onlyMatches || v.wrap {
		return max(v.first, v.next-1) // a line can take many rows, or none
	}
	return max(v.first, v.next-m.bodyRows())
}

// logTop is the first line on screen.
func (m Model) logTop() int {
	v := m.logs
	last := m.lastTop()
	if !v.paused {
		return last
	}
	return max(v.first, min(v.top, last))
}

// scrollLogs moves the view and holds it there. New lines are still saved.
func (m *Model) scrollLogs(top int) {
	v := m.logs
	if !v.paused {
		v.paused, v.pausedAt = true, v.next
		if v.wrap && !v.onlyMatches {
			top -= max(0, m.bodyRows()-2) // the end shows many lines, although its top is the last one
		}
	}
	v.top = top
	v.top = m.logTop()
}

func (m *Model) handleLogKey(msg tea.KeyPressMsg) tea.Cmd {
	v, key := m.logs, msg.String()
	switch {
	case v.save.asking:
		return m.handleSaveKey(msg)
	case v.save.running && !v.typing && slices.Contains([]string{"q", "esc", "x", "p"}, key):
		m.notice = "still saving, one moment" // these would end the log
		return nil
	}
	if v.alike.open {
		return m.handleAlikeKey(key)
	}
	if v.typing {
		switch {
		case key == "ctrl+r":
			v.regex = !v.regex
			return v.setQuery(v.query)
		case key == "enter" && v.findErr != nil:
			m.notice = "this regex does not work yet: " + v.findErr.Error()
			return nil
		case key == "enter":
			v.typing = false
			if v.query == "" {
				return nil
			}
			v.jump = true
			return v.search()
		case key == "backspace":
			letters := []rune(v.query)
			return v.setQuery(string(letters[:max(0, len(letters)-1)]))
		case msg.Text != "":
			return v.setQuery(v.query + msg.Text)
		}
	}

	switch key {
	case "q":
		return tea.Quit
	case "esc":
		if v.typing || v.query != "" {
			v.typing = false
			return v.setQuery("")
		}
		if v.problems {
			return m.toggleProblems()
		}
		if v.only != nil { // back to the list you came from
			return tea.Batch(v.showOnly(nil), m.openAlike())
		}
		v.stop()
		m.logs = nil
		m.refresh()
		return nil
	}
	if v.store == nil {
		return nil // still opening, or it failed
	}

	switch key {
	case "/":
		v.typing = true
	case "tab":
		m.toggleMatches()
	case "n", "N":
		if !v.isFiltering() {
			m.notice = "press / to find something first"
			return nil
		}
		i, found := slices.BinarySearch(v.matches, v.match)
		switch {
		case v.match < 0:
			i = len(v.matches) - 1
		case key == "n":
			i--
		case found:
			i++
		}
		m.jumpToMatch(i)
	case "up", "k":
		m.moveLogs(-1)
		return m.olderAtTop()
	case "down", "j":
		if v.paused {
			m.moveLogs(1)
		}
	case "pgup":
		m.moveLogs(-m.bodyRows())
		return m.olderAtTop()
	case "pgdown":
		if v.paused {
			m.moveLogs(m.bodyRows())
		}
	case "home", "g":
		m.scrollLogs(v.first)
		return m.loadOlder()
	case "e":
		return m.toggleProblems()
	case "s":
		return m.openAlike()
	case "S":
		m.askSave()
	case "w":
		v.wrap, v.left = !v.wrap, 0
	case "v":
		v.raw, v.left = !v.raw, 0
	case "p":
		if v.isApp() {
			m.notice = "open one pod to see the log from before its last restart"
			return nil
		}
		v.previous = !v.previous
		return m.startStream(v.container)
	case "end", "G":
		v.paused, v.match = false, -1
	case "left", "h":
		v.left = max(0, v.left-sideStep)
	case "right", "l":
		if !v.wrap {
			v.left += sideStep
		}
	case "x":
		if len(v.containers) > 1 {
			return m.startStream((v.container + 1) % len(v.containers))
		}
	}
	return nil
}
