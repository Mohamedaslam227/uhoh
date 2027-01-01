package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// picker is a box where you type to choose something.
type picker struct {
	open  bool
	title string
	query string
	all   []choice
	shown []choice
	list  list
}

type choice struct {
	kind, name string
	choose     func(*Model) tea.Cmd
}

type clusterOpened struct {
	session int
	name    string
	source  Source
	err     error
}

// notice is a message for the user.
type notice string

func (m *Model) openPicker(title string, choices []choice) {
	m.stopFinding()
	m.picker = picker{open: true, title: title, all: choices, shown: choices}
}

// pickAnything finds views, namespaces, clusters and pods in one place.
func (m *Model) pickAnything() {
	var all []choice
	for i, name := range places() {
		all = append(all, choice{"view", name, func(m *Model) tea.Cmd { return m.goTo(i) }})
	}
	all = append(all, choice{"action", "Switch layout", func(m *Model) tea.Cmd { return m.switchLayout() }})
	all = append(all, choice{"action", "Choose colours", func(m *Model) tea.Cmd { m.pickColours(); return nil }})
	all = append(all, m.alertChoice())
	all = append(all, choice{"view", "History: what you did with uhoh", func(m *Model) tea.Cmd { return m.openHistory() }})
	all = append(all, m.forwardChoices()...)
	all = append(all, m.namespaceChoices()...)
	all = append(all, m.clusterChoices()...)
	for _, r := range m.desk.others {
		all = append(all, choice{"resource", r.Title + "  " + r.Group, func(m *Model) tea.Cmd {
			m.desk.other = r
			return m.goTo(otherPlace)
		}})
	}
	for _, n := range m.namespaces {
		for _, p := range m.pods[n.name] {
			all = append(all, choice{"pod", p.Namespace + "/" + p.Name, func(m *Model) tea.Cmd {
				return tea.Batch(m.goTo(podsPlace), m.openDetail(kubernetes.Pods, kubernetes.Row{Namespace: p.Namespace, Name: p.Name}))
			}})
		}
	}
	m.openPicker("Go to anything", all)
}

func (m *Model) pickCluster() { m.openPicker("Switch cluster", m.clusterChoices()) }

func (m *Model) pickNamespace() { m.openPicker("Choose a namespace", m.namespaceChoices()) }

func (m *Model) clusterChoices() []choice {
	var all []choice
	for _, name := range m.opts.Contexts {
		all = append(all, choice{"cluster", name, func(m *Model) tea.Cmd { return m.switchCluster(name) }})
	}
	return all
}

func (m *Model) namespaceChoices() []choice {
	if m.opts.Namespace != "" {
		return nil // started with -n, so only that one is loaded
	}
	use := func(name string) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			m.desk.namespace = name
			m.desk.changes, m.desk.changesAt, m.desk.versions = nil, time.Time{}, versions{} // of the other namespace
			m.desk.unanswered, m.desk.stuck, m.desk.crons, m.desk.cronsAt = nil, nil, nil, time.Time{}
			return m.goTo(m.desk.place)
		}
	}
	all := []choice{{"namespace", "all namespaces", use("")}}
	for _, n := range m.namespaces {
		all = append(all, choice{"namespace", n.name, use(n.name)})
	}
	return all
}

func (m *Model) handlePickerKey(msg tea.KeyPressMsg) tea.Cmd {
	p, page := &m.picker, max(1, m.height-10)
	move := func(row int) { p.list.moveTo(row, len(p.shown), page) }
	switch msg.String() {
	case "esc":
		m.picker = picker{}
		return nil
	case "enter":
		if len(p.shown) == 0 {
			return nil
		}
		chosen := p.shown[p.list.cursor]
		m.picker = picker{}
		return chosen.choose(m)
	case "up":
		move(p.list.cursor - 1)
		return nil
	case "down":
		move(p.list.cursor + 1)
		return nil
	case "pgup":
		move(p.list.cursor - page)
		return nil
	case "pgdown":
		move(p.list.cursor + page)
		return nil
	case "backspace":
		if letters := []rune(p.query); len(letters) > 0 {
			p.query = string(letters[:len(letters)-1])
		}
	default:
		p.query += msg.Text
	}
	p.shown = filter(p.all, p.query, func(c choice) string { return c.kind + " " + c.name })
	p.list = list{}
	return nil
}

func (m Model) drawPicker(width, height int) []string {
	t, p := m.theme, m.picker
	lines := []string{
		"  " + t.strong.Render(p.title) + "  " + t.key.Render(p.query+"▏") + t.muted.Render(" "+plural(len(p.shown), "result")),
		"",
	}
	if len(p.shown) == 0 {
		return append(lines, "  "+t.muted.Render("Nothing matches"))
	}
	for i := p.list.top; i < min(len(p.shown), p.list.top+height-2); i++ {
		c := p.shown[i]
		current := ""
		if c.kind == "cluster" && c.name == m.opts.Cluster {
			current = "  current"
		}
		if c.kind == "colours" && c.name == m.colours {
			current = "  current"
		}
		lines = append(lines, m.row(width, i == p.list.cursor, []cell{
			{t.muted, fit(c.kind, 11)}, {t.text, c.name}, {t.muted, current},
		}))
	}
	return lines
}

// switchCluster connects in the background. Your kubeconfig is not changed.
func (m *Model) switchCluster(name string) tea.Cmd {
	if name == m.opts.Cluster || m.opts.Connect == nil {
		return nil
	}
	connect, session := m.opts.Connect, m.session
	return func() tea.Msg {
		source, err := connect(name)
		return clusterOpened{session, name, source, err}
	}
}

func (m Model) enterCluster(msg clusterOpened) (tea.Model, tea.Cmd) {
	if msg.session != m.session {
		return m, nil // you already chose another one
	}
	if msg.err != nil {
		m.notice = strings.ReplaceAll(msg.err.Error(), "\n", " ")
		return m, nil
	}
	m.cancel() // stops everything that belongs to the old cluster

	opts := m.opts
	opts.Cluster, opts.Context, opts.Namespace, opts.Layout, opts.Colours, opts.Quiet = msg.name, msg.name, "", m.layout, m.colours, m.quiet
	next := New(m.parent, msg.source, opts)
	next.session = m.session + 1
	next.logins, next.dataSeq, next.logSeq, next.changeSeq = m.logins, m.dataSeq, m.logSeq, m.changeSeq
	next.paperSeq = m.paperSeq
	next.width, next.height, next.dark, next.theme = m.width, m.height, m.dark, m.theme
	return next, next.Init()
}
