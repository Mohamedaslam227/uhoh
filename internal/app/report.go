package app

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/hide"
	"github.com/Mohamedaslam227/uhoh/internal/logline"
	"github.com/Mohamedaslam227/uhoh/internal/logstore"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	reportLines      = 500 // of each log, to count what goes wrong
	reportShown      = 40  // the last ones, which stand in the report
	reportContainers = 4
	reportKinds      = 8
	reportLogTime    = 8 * time.Second
	reportQuiet      = 700 * time.Millisecond // no new line for so long means we have the old ones
)

// reportLog is the end of one log.
type reportLog struct {
	container string
	previous  bool // from before the last restart
	lines     []logstore.Line
	problem   string // why there are none
}

// reportFacts is all that goes into a report.
type reportFacts struct {
	now       time.Time
	cluster   string
	pod       kubernetes.Pod
	use       string
	change    string // in words, or ""
	changedAt time.Time
	checkup   string
	others    []string // other pods in trouble in this namespace
	events    []kubernetes.Event
	eventsErr error
	logs      []reportLog
}

type reportReady struct {
	seq  int
	text string
}

// openReport gathers what is known about a pod, and shows it as a page to read
// before you save it.
func (m *Model) openReport(t target) tea.Cmd {
	p, ok := m.podAt(kubernetes.Row{Namespace: t.namespace, Name: t.name})
	if !ok {
		m.notice = "this pod no longer exists"
		return nil
	}
	now := time.Now()
	f := reportFacts{now: now, cluster: m.opts.Cluster, pod: p, change: m.changeFact(p), checkup: strings.Join(m.podRisks(p), ", ")}
	if change, _, ok := m.lastChange(p); ok {
		f.changedAt = change.Created
	}
	if use, ok := m.desk.usage.Pods[p.Namespace+"/"+p.Name]; ok {
		f.use = cpuText(use.CPU) + " CPU, " + memoryText(use.Memory) + " memory"
		if p.Limits.Memory > 0 {
			f.use += " of " + memoryText(p.Limits.Memory) + " allowed"
		}
	}
	for _, other := range m.problems(p.Namespace) {
		if other.Name != p.Name {
			f.others = append(f.others, other.Name+": "+describe(other))
		}
	}
	page := m.openPaper(paper{badge: "incident report", title: p.Name, note: "gathering events and logs…",
		lines: func(m Model, _ int) []string {
			return []string{"", m.theme.muted.Render("This takes a few seconds…")}
		}})
	source, ctx, seq := m.source, m.ctx, page.seq
	return func() tea.Msg {
		gatherReport(ctx, source, &f)
		return reportReady{seq, writeReport(f)}
	}
}

// gatherReport reads what the screen doesn't have yet. What fails is said in the
// report, because the rest is still useful.
func gatherReport(ctx context.Context, source Source, f *reportFacts) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	p := f.pod
	names := p.ContainerNames()
	for _, name := range names[:min(len(names), reportContainers)] {
		if p.Restarts > 0 {
			f.logs = append(f.logs, reportLog{container: name, previous: true})
		}
		f.logs = append(f.logs, reportLog{container: name})
	}
	var wait sync.WaitGroup
	wait.Go(func() { f.events, f.eventsErr = source.Events(ctx, p.Namespace, p.Name) })
	for i := range f.logs {
		log := &f.logs[i]
		wait.Go(func() { log.lines, log.problem = lastLines(ctx, source, p, log.container, log.previous) })
	}
	wait.Wait()
}

// lastLines reads the end of a log. A stream never says that the old lines are
// done, so we stop when it is quiet.
func lastLines(ctx context.Context, source Source, p kubernetes.Pod, container string, previous bool) ([]logstore.Line, string) {
	ctx, cancel := context.WithTimeout(ctx, reportLogTime)
	defer cancel()
	var mu sync.Mutex
	var lines []logstore.Line
	problem := ""
	quiet := time.AfterFunc(reportLogTime, cancel)
	defer quiet.Stop()
	source.StreamLogs(ctx, kubernetes.LogQuery{Namespace: p.Namespace, Pod: p.Name, Container: container, Tail: reportLines, Previous: previous}, kubernetes.LogOutput{
		Line: func(when time.Time, text string) {
			mu.Lock()
			defer mu.Unlock()
			if lines = append(lines, logstore.Line{Time: when, Text: text}); len(lines) >= reportLines {
				cancel()
			}
			quiet.Reset(reportQuiet)
		},
		Status: func(text string, bad bool) {
			mu.Lock()
			defer mu.Unlock()
			if problem = ""; bad {
				problem = text
			}
			quiet.Reset(2 * reportQuiet)
		},
	})
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(lines), problem
}

// writeReport makes the Markdown. Everything that comes from outside goes through
// hidden, so no secret can slip in.
func writeReport(f reportFacts) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }
	p := f.pod

	line("# Incident report: %s", cell1(p.Name))
	line("")
	line("Made with uhoh on %s UTC. All times are in UTC.", stamp(f.now))
	line("")
	line("**State:** %s", cell1(describe(p)))
	line("")
	line("| | |")
	line("|---|---|")
	fact := func(name, value string) {
		if value != "" {
			line("| %s | %s |", name, cell1(value))
		}
	}
	fact("Cluster", shortName(f.cluster))
	fact("Namespace", p.Namespace)
	fact("Belongs to", p.Owner)
	fact("Kubernetes says", p.State)
	fact("Ready", p.Ready+" containers")
	fact("Restarts", fmt.Sprint(p.Restarts))
	if !p.NotReadySince.IsZero() {
		fact("Not ready since", stamp(p.NotReadySince))
	}
	fact("Started", stamp(p.Created))
	fact("Image", p.Image)
	fact("Node", p.Node)
	fact("Uses now", f.use)
	fact("Last change", f.change)
	fact("Check-up", f.checkup)
	line("")
	if f.change != "" {
		line("A change shortly before a problem does not prove that it is the cause.")
		line("")
	}

	line("## Timeline")
	line("")
	writeTimeline(line, stamp, f)

	line("## What went wrong in the log")
	line("")
	writeKinds(line, stamp, f.logs)

	for _, log := range f.logs {
		name := "## Last lines of " + cell1(log.container)
		if log.previous {
			name += ", before the last restart"
		}
		line("%s", name)
		line("")
		if len(log.lines) == 0 {
			line("%s", cell1(cmp.Or(log.problem, "It has written nothing.")))
			line("")
			continue
		}
		var text []string
		for _, l := range log.lines[max(0, len(log.lines)-reportShown):] {
			text = append(text, l.Time.UTC().Format(time.TimeOnly)+"  "+l.Text)
		}
		all, _ := hide.Secrets(strings.Join(text, "\n")) // together, because a key can have many lines
		fence := fenceFor(all)
		line("%stext", fence)
		line("%s", all)
		line("%s", fence)
		line("")
	}

	if len(f.others) > 0 {
		line("## Also in trouble in this namespace")
		line("")
		for _, other := range f.others[:min(len(f.others), 15)] {
			line("- %s", cell1(other))
		}
		if more := len(f.others) - 15; more > 0 {
			line("- and %d more", more)
		}
		line("")
	}
	line("## To fill in")
	line("")
	for _, question := range []string{"Who noticed it, and how?", "What did users see, and for how long?", "What was the cause?", "What fixed it?", "What will stop it from happening again?"} {
		line("- **%s**", question)
	}
	return b.String()
}

func writeTimeline(line func(string, ...any), stamp func(time.Time) string, f reportFacts) {
	type moment struct {
		at   time.Time
		what string
	}
	all := []moment{{f.pod.Created, "this pod was made"}}
	if !f.changedAt.IsZero() {
		all = append(all, moment{f.changedAt, "last change of the app"})
	}
	if !f.pod.NotReadySince.IsZero() {
		all = append(all, moment{f.pod.NotReadySince, "not ready since this moment"})
	}
	for _, e := range f.events {
		what := e.Reason + ": " + e.Message
		if e.Count > 1 {
			what += fmt.Sprintf(" (%d times, this was the last)", e.Count)
		}
		all = append(all, moment{e.Last, what})
	}
	slices.SortStableFunc(all, func(a, b moment) int { return a.at.Compare(b.at) })
	line("| Time | What |")
	line("|---|---|")
	for _, one := range all[max(0, len(all)-40):] {
		line("| %s | %s |", stamp(one.at), cell1(one.what))
	}
	line("")
	if f.eventsErr != nil {
		line("The events could not be read: %s", cell1(f.eventsErr.Error()))
		line("")
	}
}

func writeKinds(line func(string, ...any), stamp func(time.Time) string, logs []reportLog) {
	kinds, read := map[logKind]kindCount{}, 0
	for _, log := range logs {
		for _, l := range log.lines {
			read++
			if kind := kindOf(l.Text); kind.level >= logline.Warn {
				kinds[kind] = kinds[kind].plus(kindCount{1, l.Time, l.Time, l})
			}
		}
	}
	if len(kinds) == 0 {
		line("No errors or warnings in the last %s.", plural(read, "line"))
		line("")
		return
	}
	line("Counted in the last %s. `#` stands for a part that is different each time.", plural(read, "line"))
	line("")
	line("| Times | Level | First | Last | Line |")
	line("|---|---|---|---|---|")
	list := alikeList{kinds: kinds}
	sorted := list.sorted()
	for _, kind := range sorted[:min(len(sorted), reportKinds)] {
		c := kinds[kind]
		line("| %d | %s | %s | %s | %s |", c.count, kind.level, stamp(c.first), stamp(c.last), cell1(kind.text))
	}
	if more := len(sorted) - reportKinds; more > 0 {
		line("")
		line("And %s.", plural(more, "other kind"))
	}
	line("")
}

// cell1 makes a text from outside safe to stand in one line or cell of Markdown.
func cell1(text string) string {
	text, _ = hide.Secrets(oneLine(strings.ReplaceAll(text, "\n", " ")))
	return strings.NewReplacer("|", `\|`, "<", "&lt;", "`", "'").Replace(text)
}

var ticks = regexp.MustCompile("`+")

// fenceFor is longer than any row of ` in the text, so the text can't end the block.
func fenceFor(text string) string {
	longest := 2
	for _, found := range ticks.FindAllString(text, -1) {
		longest = max(longest, len(found))
	}
	return strings.Repeat("`", longest+1)
}

func (m *Model) showReport(msg reportReady) {
	p := m.paper
	if p == nil || p.seq != msg.seq {
		return
	}
	p.text = msg.text
	p.note = "Read it before you share it: uhoh hides what looks like a password, but can't know them all"
	if n := strings.Count(msg.text, hide.Mark); n > 0 {
		p.note = plural(n, "value") + " hidden, but uhoh can't know every secret: read it before you share it"
	}
	p.file = "incident-" + p.title + "-" + time.Now().Format("20060102-1504") + ".md"
	p.lines = func(m Model, width int) []string { return m.markdownLines(msg.text, width) }
}
