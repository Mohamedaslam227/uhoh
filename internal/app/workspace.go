package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	tableRefresh = 5 * time.Second
	usageRefresh = 15 * time.Second
	trendLength  = 40
	// changesRefresh is slow, because this reads every version of every app.
	changesRefresh = time.Minute
)

// The sidebar: the overview, then every kind of resource.
const (
	overviewPlace = 0
	podsPlace     = 1
	otherPlace    = -1 // a resource that is not in the sidebar
)

// places are the titles in the sidebar, in order.
func places() []string {
	names := []string{"Overview"}
	for _, r := range kubernetes.Resources {
		names = append(names, r.Title)
	}
	for _, v := range podViews() {
		names = append(names, v.title)
	}
	return names
}

// desk is what the workspace layout remembers.
type desk struct {
	place         int // what is open
	onSidebar     bool
	sidebarCursor int
	namespace     string // empty means all

	columns []string
	rows    []deskRow // after find and sort
	total   int       // before find
	list    list
	sort    int // position in podSorts

	// The open table. Pods don't need it, because they are always live.
	seq         int // grows with each new table, so late answers are ignored
	ctx         context.Context
	cancel      context.CancelFunc
	other       kubernetes.Resource   // open at otherPlace
	others      []kubernetes.Resource // everything else this cluster has
	table       kubernetes.Table
	tableLoaded bool
	tableErr    error

	usageSeq   int
	usage      kubernetes.Usage
	usageErr   error
	usageKnown bool
	nodes      []kubernetes.NodeUsage         // also known without metrics-server
	cpu, mem   []float64                      // how full the cluster was, oldest first
	podUse     map[string][]kubernetes.Amount // of each pod, oldest first
	warnings   []kubernetes.Event
	warnErr    error
	changes    []kubernetes.Row // the newest ones, for the overview
	changesAt  time.Time
	versions   versions
	unanswered []string // Services with pods, but none of them ready
	stuck      []string // Deployments with a new version that doesn't start
	crons      []string // CronJobs that failed or are late, with which of the two
	cronsAt    time.Time

	detail    *detail // the open item, or nil
	detailSeq int     // grows with each tab, so late answers are ignored
}

type deskRow struct {
	row      kubernetes.Row
	health   health
	finished bool
	kind     classify.Kind
}

// detail is one item, with tabs.
type detail struct {
	resource kubernetes.Resource
	row      kubernetes.Row
	columns  []kubernetes.Column
	tabs     []string
	tab      int
	top      int

	seq       int
	loading   bool
	err       error
	yaml      string
	events    []kubernetes.Event
	revisions []kubernetes.Revision
	links     []kubernetes.Link
}

type (
	tableLoaded struct {
		session, seq int
		table        kubernetes.Table
		err          error
	}
	tableTick   struct{ session, seq int }
	usageLoaded struct {
		session, seq int
		usage        kubernetes.Usage
		err          error
		warnings     []kubernetes.Event
		warnErr      error
		changes      []kubernetes.Row
		versions     versions
		changesKnown bool

		unanswered, stuck, crons                 []string
		servicesKnown, rolloutsKnown, cronsAsked bool
	}
	usageTick    struct{ session, seq int }
	detailLoaded struct {
		session, seq int
		yaml         string
		events       []kubernetes.Event
		revisions    []kubernetes.Revision
		links        []kubernetes.Link
		err          error
	}
)

func (d desk) resource() kubernetes.Resource {
	switch d.place {
	case overviewPlace:
		return kubernetes.Pods
	case otherPlace:
		return d.other
	}
	if _, ok := d.view(); ok {
		return kubernetes.Pods
	}
	return kubernetes.Resources[d.place-1]
}

// isLive means the rows come from the pod watch, not from a table.
func (d desk) isLive() bool {
	_, view := d.view()
	return view || d.place == overviewPlace || d.place == podsPlace
}

func (d desk) title() string {
	if d.place == otherPlace {
		return d.other.Title
	}
	return places()[d.place]
}

// isPods means that every row is a pod with the usual columns.
func (d desk) isPods() bool {
	view, _ := d.view()
	return view.podTable || d.place == podsPlace
}

// goTo opens a place in the workspace, also when you come from the map.
func (m *Model) goTo(place int) tea.Cmd {
	m.stopFinding()
	m.layout = WorkspaceLayout
	return tea.Batch(m.openPlace(place), m.restartUsage())
}

func (m *Model) openPlace(place int) tea.Cmd {
	d := &m.desk
	if d.cancel != nil {
		d.cancel() // the old table is no longer on screen
	}
	d.seq++
	d.place, d.sidebarCursor, d.onSidebar = place, max(0, place), false
	d.detail, d.list = nil, list{}
	d.table, d.tableLoaded, d.tableErr = kubernetes.Table{}, false, nil
	m.rebuildRows()
	if d.isLive() || !m.layoutNow().tables {
		return nil
	}
	d.ctx, d.cancel = context.WithCancel(m.ctx)
	return m.loadTable()
}

type resourcesFound struct {
	session   int
	resources []kubernetes.Resource
}

// findResources asks once what this cluster has. If that fails, the sidebar still
// has everything common.
func (m Model) findResources() tea.Cmd {
	source, ctx, session := m.source, m.ctx, m.session
	return func() tea.Msg {
		resources, err := source.AllResources(ctx)
		if err != nil {
			return nil
		}
		return resourcesFound{session, resources}
	}
}

func (m Model) loadTable() tea.Cmd {
	d, session, source := m.desk, m.session, m.source
	return func() tea.Msg {
		table, err := source.List(d.ctx, d.resource(), d.namespace)
		return tableLoaded{session, d.seq, table, err}
	}
}

func (m *Model) showTable(msg tableLoaded) tea.Cmd {
	d := &m.desk
	if msg.session != m.session || msg.seq != d.seq {
		return nil
	}
	if d.tableErr = msg.err; msg.err == nil {
		d.table, d.tableLoaded = msg.table, true
		if d.resource().Name == kubernetes.Nodes.Name && d.resource().Path == kubernetes.Nodes.Path {
			d.table = m.withRoom(msg.table)
		}
	}
	m.rebuildRows()
	// The next refresh is planned only after this one, so they never pile up.
	every := tableRefresh
	if d.resource().Name == kubernetes.Changes.Name {
		every = 30 * time.Second // this one asks for a lot
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return tableTick{msg.session, msg.seq} })
}

// restartUsage loads usage now, and keeps loading while the workspace is open.
func (m *Model) restartUsage() tea.Cmd {
	m.desk.usageSeq++
	return m.loadUsage()
}

func (m Model) loadUsage() tea.Cmd {
	if !m.layoutNow().tables {
		return nil
	}
	source, ctx, namespace := m.source, m.ctx, m.desk.namespace
	msg := usageLoaded{session: m.session, seq: m.desk.usageSeq}
	// Reading the changes is more work for the cluster, so we do it less often.
	wantChanges := m.desk.place == overviewPlace && time.Since(m.desk.changesAt) > changesRefresh
	onOverview := m.desk.place == overviewPlace
	// A cluster can have thousands of old Jobs, so this is also less often.
	wantCrons := onOverview && time.Since(m.desk.cronsAt) > changesRefresh
	brokenOnes := func(r kubernetes.Resource, reason string) (names []string, known bool) {
		if !onOverview {
			return nil, false
		}
		table, err := source.List(ctx, r, namespace)
		if err != nil {
			return nil, false // the overview is still useful without them
		}
		for _, row := range table.Rows {
			if rowHealth(table.Columns, row) != broken {
				continue
			}
			name := row.Namespace + "/" + row.Name
			at := slices.IndexFunc(table.Columns, func(c kubernetes.Column) bool { return c.Name == reason })
			if at >= 0 && at < len(row.Cells) {
				name += " (" + row.Cells[at] + ")"
			}
			names = append(names, name)
		}
		return names, true
	}
	return func() tea.Msg {
		var wait sync.WaitGroup
		wait.Go(func() { msg.unanswered, msg.servicesKnown = brokenOnes(kubernetes.Services, "") })
		wait.Go(func() { msg.stuck, msg.rolloutsKnown = brokenOnes(kubernetes.Deployments, "") })
		wait.Go(func() {
			if wantCrons {
				msg.cronsAsked = true
				msg.crons, _ = brokenOnes(kubernetes.CronJobs, kubernetes.LastRunColumn)
			}
		})
		wait.Go(func() { msg.usage, msg.err = source.Usage(ctx) })
		wait.Go(func() { msg.warnings, msg.warnErr = source.Warnings(ctx, namespace) })
		wait.Go(func() {
			if !wantChanges {
				return
			}
			table, err := source.List(ctx, kubernetes.Changes, namespace)
			if err != nil {
				return // the overview is still useful without them
			}
			msg.changesKnown, msg.versions = true, versionsIn(table.Rows)
			for _, r := range table.Rows {
				if len(r.Cells) >= 4 && len(msg.changes) < 5 {
					msg.changes = append(msg.changes, r)
				}
			}
		})
		wait.Wait()
		return msg
	}
}

func (m *Model) showUsage(msg usageLoaded) tea.Cmd {
	d := &m.desk
	if msg.session != m.session || msg.seq != d.usageSeq {
		return nil
	}
	d.usageErr, d.warnErr = msg.err, msg.warnErr
	if msg.warnErr == nil {
		d.warnings = msg.warnings
	}
	if len(msg.usage.Nodes) > 0 {
		d.nodes = msg.usage.Nodes
	}
	if msg.changesKnown {
		d.changes, d.changesAt, d.versions = msg.changes, time.Now(), msg.versions
	}
	if msg.servicesKnown {
		d.unanswered = msg.unanswered
	}
	if msg.rolloutsKnown {
		d.stuck = msg.stuck
	}
	if msg.cronsAsked {
		d.crons, d.cronsAt = msg.crons, time.Now()
	}
	if msg.err == nil {
		podUse := make(map[string][]kubernetes.Amount, len(msg.usage.Pods)) // pods that are gone are not copied
		for name, use := range msg.usage.Pods {
			podUse[name] = keepLast(append(d.podUse[name], use), trendLength)
		}
		d.podUse = podUse
		d.usage, d.usageKnown = msg.usage, true
		used, capacity := msg.usage.Total()
		d.cpu = keepLast(append(d.cpu, share(used.CPU, capacity.CPU)), trendLength)
		d.mem = keepLast(append(d.mem, share(used.Memory, capacity.Memory)), trendLength)
	}
	m.rebuildRows()
	return tea.Tick(usageRefresh, func(time.Time) tea.Msg { return usageTick{msg.session, msg.seq} })
}

func keepLast[T any](values []T, n int) []T { return values[max(0, len(values)-n):] }

func share(used, capacity int64) float64 {
	if capacity <= 0 {
		return 0
	}
	return float64(used) / float64(capacity)
}

// podSorts are the ways to order pods. Problems first is the default.
var podSorts = []string{"problems", "cpu", "memory", "restarts", "newest"}

// rebuildRows works out the list on screen. The cursor stays on the same item.
func (m *Model) rebuildRows() {
	d := &m.desk
	if !m.layoutNow().tables {
		return
	}
	var old kubernetes.Row
	if r, ok := m.selectedRow(); ok {
		old = r.row
	}

	var rows []deskRow
	view, isView := d.view()
	switch {
	case d.place == overviewPlace:
		for _, p := range m.problems(d.namespace) {
			rows = append(rows, m.podRow(p))
		}
		d.columns = nil
	case isView:
		d.columns, rows = view.columns, view.rows(*m)
	case d.isPods():
		d.columns, rows = podColumns, m.podTable(m.podsShown())
	default:
		d.columns = nil
		for _, c := range d.table.Columns {
			if !c.Wide {
				d.columns = append(d.columns, strings.ToUpper(c.Name))
			}
		}
		for _, r := range d.table.Rows {
			rows = append(rows, deskRow{row: r, health: rowHealth(d.table.Columns, r), kind: classify.App})
		}
	}

	d.total = len(rows)
	d.rows = filter(rows, m.query, func(r deskRow) string {
		return r.row.Namespace + " " + strings.Join(r.row.Cells, " ")
	})
	i := slices.IndexFunc(d.rows, func(r deskRow) bool {
		return r.row.Namespace == old.Namespace && r.row.Name == old.Name && r.row.Created.Equal(old.Created)
	})
	if i < 0 {
		i = d.list.cursor
	}
	d.list.moveTo(i, len(d.rows), m.deskListRows())
}

// podsShown are the pods of the chosen namespace, in the order you chose with s.
func (m Model) podsShown() []kubernetes.Pod {
	d := m.desk
	var pods []kubernetes.Pod
	for _, n := range m.namespaces {
		if d.namespace == "" || d.namespace == n.name {
			pods = append(pods, m.pods[n.name]...)
		}
	}
	use := func(p kubernetes.Pod) kubernetes.Amount { return d.usage.Pods[p.Namespace+"/"+p.Name] }
	slices.SortStableFunc(pods, func(a, b kubernetes.Pod) int {
		switch podSorts[d.sort] {
		case "cpu":
			return cmp.Compare(use(b).CPU, use(a).CPU)
		case "memory":
			return cmp.Compare(use(b).Memory, use(a).Memory)
		case "restarts":
			return cmp.Compare(b.Restarts, a.Restarts)
		case "newest":
			return b.Created.Compare(a.Created)
		default:
			return cmp.Compare(rank(a), rank(b))
		}
	})
	return pods
}

var podColumns = []string{"NAME", "READY", "STATUS", "RESTARTS", "CPU", "MEMORY", "AGE", "TYPE"}

// podTable makes one row for each pod, with the cells of podColumns.
func (m Model) podTable(pods []kubernetes.Pod) []deskRow {
	rows := make([]deskRow, len(pods))
	for i, p := range pods {
		rows[i] = m.podRow(p)
	}
	return rows
}

func (m Model) podRow(p kubernetes.Pod) deskRow {
	cpu, memory := "-", "-"
	if use, ok := m.desk.usage.Pods[p.Namespace+"/"+p.Name]; ok {
		cpu, memory = cpuText(use.CPU), memoryText(use.Memory)
	}
	kind := ""
	if p.Kind != classify.App {
		kind = string(p.Kind)
	}
	return deskRow{
		row: kubernetes.Row{
			Namespace: p.Namespace, Name: p.Name, Created: p.Created,
			Cells: []string{p.Name, p.Ready, p.State, fmt.Sprint(p.Restarts), cpu, memory, kubernetes.Age(p.Created, time.Now()), kind},
		},
		health: healthOf(p), finished: isFinished(p), kind: p.Kind,
	}
}

// rowHealth reads the health of any resource from the columns it has.
func rowHealth(columns []kubernetes.Column, r kubernetes.Row) health {
	// A stuck rollout goes before everything else, also if the old pods still work.
	at := slices.IndexFunc(columns, func(c kubernetes.Column) bool { return c.Name == kubernetes.RolloutColumn })
	if at >= 0 && at < len(r.Cells) && strings.HasPrefix(r.Cells[at], kubernetes.StuckRollout) {
		return broken
	}
	desired := ""
	for i, c := range columns {
		if i >= len(r.Cells) {
			break
		}
		value := r.Cells[i]
		switch strings.ToLower(c.Name) {
		case "desired":
			desired = value
		case "ready":
			ready, total, isPair := strings.Cut(value, "/")
			if isPair && ready != total || !isPair && desired != "" && value != desired {
				return warning
			}
		case strings.ToLower(kubernetes.RolloutColumn):
			if value != "done" && value != "-" && value != "?" {
				return changing
			}
		case strings.ToLower(kubernetes.PressureColumn):
			switch {
			case value == "none", value == "?":
			case strings.HasPrefix(value, kubernetes.AlmostFull):
				return warning
			default:
				return broken // Kubernetes stops pods to make room
			}
		case strings.ToLower(kubernetes.LastRunColumn):
			switch {
			case strings.HasPrefix(value, kubernetes.FailedRun), strings.HasPrefix(value, kubernetes.LateRun):
				return broken
			case value == kubernetes.NoSuccess:
				return warning
			case value == "running":
				return changing
			}
		case strings.ToLower(kubernetes.PodsReadyColumn):
			ready, total, isPair := strings.Cut(value, "/")
			switch {
			case isPair && ready == "0":
				return broken // nobody answers
			case isPair && ready != total, value == kubernetes.NoPods:
				return warning // without pods it may be switched off on purpose
			}
		case "type":
			if value == "Warning" {
				return warning
			}
		case "status":
			switch {
			case value == "NotReady" || strings.HasPrefix(value, "NotReady,") || value == "Failed" || value == "failed" || value == "Lost":
				return broken
			case value == "Pending" || value == "Terminating" || strings.HasPrefix(value, "pending-") || value == "uninstalling":
				return changing
			}
		}
	}
	return healthy
}

func (m Model) selectedRow() (deskRow, bool) {
	if m.desk.list.cursor >= len(m.desk.rows) {
		return deskRow{}, false
	}
	return m.desk.rows[m.desk.list.cursor], true
}

// openDetail opens one item and loads its first tab.
func (m *Model) openDetail(r kubernetes.Resource, row kubernetes.Row) tea.Cmd {
	d := &detail{resource: r, row: row, columns: m.desk.table.Columns}
	switch r.Name {
	case kubernetes.Deployments.Name:
		d.tabs = []string{"Facts", "History", "Events", "YAML"}
	case kubernetes.Helm.Name:
		d.tabs = []string{"Facts", "History"}
	case kubernetes.Secrets.Name:
		d.tabs = []string{"Facts", "Events"} // never the contents
	case kubernetes.Events.Name, kubernetes.Changes.Name:
		d.tabs = []string{"Facts"}
	case kubernetes.Pods.Name:
		d.tabs = []string{"Facts", "Connected", "Events", "YAML"}
	default:
		d.tabs = []string{"Facts", "Events", "YAML"}
	}
	m.desk.detail = d
	m.desk.onSidebar = false
	m.stopFinding()
	return m.loadTab(0)
}

func (m *Model) loadTab(tab int) tea.Cmd {
	d := *m.desk.detail // a copy, so a late answer can't change an older screen
	m.desk.detail = &d
	d.tab = (tab + len(d.tabs)) % len(d.tabs)
	d.top, d.err, d.loading = 0, nil, d.tabs[d.tab] != "Facts"
	m.desk.detailSeq++
	d.seq = m.desk.detailSeq
	if !d.loading {
		return nil
	}

	source, ctx, what := m.source, m.ctx, d.tabs[d.tab]
	msg := detailLoaded{session: m.session, seq: d.seq}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, loadTimeout)
		defer cancel()
		namespace, name := d.row.Namespace, d.row.Name
		switch {
		case what == "Connected":
			msg.links, msg.err = source.Connected(ctx, namespace, name)
		case what == "YAML":
			msg.yaml, msg.err = source.YAML(ctx, d.resource, namespace, name)
		case what == "Events":
			msg.events, msg.err = source.Events(ctx, namespace, name)
			// Things of a different kind can have the same name.
			msg.events = slices.DeleteFunc(msg.events, func(e kubernetes.Event) bool {
				return e.Object != d.resource.Singular+"/"+name
			})
		case d.resource.Name == kubernetes.Helm.Name:
			msg.revisions, msg.err = source.HelmHistory(ctx, namespace, name)
		default:
			msg.revisions, msg.err = source.DeploymentHistory(ctx, namespace, name)
		}
		return msg
	}
}

func (m *Model) showDetail(msg detailLoaded) {
	if m.desk.detail == nil || msg.session != m.session || msg.seq != m.desk.detail.seq {
		return
	}
	d := *m.desk.detail
	d.loading, d.err = false, msg.err
	d.yaml, d.events, d.revisions, d.links = msg.yaml, msg.events, msg.revisions, msg.links
	m.desk.detail = &d
}

func (m Model) handleDeskKey(key string) (tea.Model, tea.Cmd) {
	d := &m.desk
	if m.help {
		if key == "q" {
			return m, tea.Quit
		}
		m.help = false
		return m, nil
	}
	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.help = true
		return m, nil
	case "f":
		m.pickNamespace()
		return m, nil
	case "n", "N":
		return m, m.nextDeskProblem(key == "N")
	case "r", "ctrl+r":
		if d.detail != nil {
			return m, m.loadTab(d.detail.tab)
		}
		return m, m.refreshNow()
	}
	switch {
	case d.onSidebar:
		return m, m.sidebarKey(key)
	case d.detail != nil:
		return m, m.detailKey(key)
	default:
		return m, m.listKey(key)
	}
}

func (m *Model) refreshNow() tea.Cmd {
	cmds := []tea.Cmd{m.restartUsage()}
	if !m.desk.isLive() {
		m.desk.seq++
		cmds = append(cmds, m.loadTable())
	}
	if !m.watching {
		m.loading = true
		cmds = append(cmds, m.load())
	}
	return tea.Batch(cmds...)
}

func (m *Model) sidebarKey(key string) tea.Cmd {
	d, last := &m.desk, len(places())-1
	switch key {
	case "up", "k":
		d.sidebarCursor = max(0, d.sidebarCursor-1)
	case "down", "j":
		d.sidebarCursor = min(last, d.sidebarCursor+1)
	case "pgup":
		d.sidebarCursor = groupBefore(d.sidebarCursor)
	case "pgdown":
		d.sidebarCursor = groupAfter(d.sidebarCursor)
	case "home", "g":
		d.sidebarCursor = 0
	case "end", "G":
		d.sidebarCursor = last
	case "enter", "right", "l":
		return m.openPlace(d.sidebarCursor)
	case "esc", "tab":
		d.onSidebar, d.sidebarCursor = false, max(0, d.place)
	}
	return nil
}

func (m *Model) listKey(key string) tea.Cmd {
	d := &m.desk
	switch key {
	case "up", "k":
		m.moveTo(d.list.cursor - 1)
	case "down", "j":
		m.moveTo(d.list.cursor + 1)
	case "pgup":
		m.moveTo(d.list.cursor - m.deskListRows())
	case "pgdown":
		m.moveTo(d.list.cursor + m.deskListRows())
	case "home", "g":
		m.moveTo(0)
	case "end", "G":
		m.moveTo(len(d.rows) - 1)
	case "left", "h", "tab", "esc":
		d.onSidebar = true
	case "/":
		m.finding = true
	case "s":
		if d.isPods() {
			d.sort = (d.sort + 1) % len(podSorts)
			m.rebuildRows()
			m.moveTo(0)
		}
	case "l":
		return m.openPodLogs()
	case "enter", "p":
		if r, ok := m.selectedRow(); ok {
			if p, found := m.podAt(r.row); found && key == "enter" && d.isPods() && opensData(p) {
				return m.openData(p.Namespace, p.Name)
			}
			return m.openDetail(d.resource(), r.row)
		}
	}
	return nil
}

// podAt finds the live pod of a row.
func (m Model) podAt(r kubernetes.Row) (kubernetes.Pod, bool) {
	for _, p := range m.pods[r.Namespace] {
		if p.Name == r.Name {
			return p, true
		}
	}
	return kubernetes.Pod{}, false
}

func (m *Model) detailKey(key string) tea.Cmd {
	d := m.desk.detail
	height := max(1, m.bodyRows()-3)
	scroll := func(top int) {
		next := *d
		next.top = max(0, min(top, len(m.detailLines(m.mainWidth()))-height))
		m.desk.detail = &next
	}
	switch key {
	case "esc":
		m.desk.detail = nil
		m.rebuildRows()
	case "l":
		if d.resource.Name == kubernetes.Pods.Name || d.resource.HasPods() {
			return m.openPodLogs()
		}
		return m.loadTab(d.tab + 1)
	case "d":
		if p, ok := m.podAt(d.row); ok && d.resource.Name == kubernetes.Pods.Name && p.Kind != classify.App {
			return m.openData(p.Namespace, p.Name)
		}
	case "tab", "right":
		return m.loadTab(d.tab + 1)
	case "shift+tab", "left", "h":
		return m.loadTab(d.tab - 1)
	case "up", "k":
		scroll(d.top - 1)
	case "down", "j":
		scroll(d.top + 1)
	case "pgup":
		scroll(d.top - height)
	case "pgdown":
		scroll(d.top + height)
	case "home", "g":
		scroll(0)
	case "end", "G":
		scroll(1 << 30)
	}
	return nil
}

// nextDeskProblem opens the next pod that needs attention.
func (m *Model) nextDeskProblem(backwards bool) tea.Cmd {
	problems := m.problems(m.desk.namespace)
	if len(problems) == 0 {
		return nil
	}
	at, step := -1, 1
	if backwards {
		at, step = 0, -1
	}
	if d := m.desk.detail; d != nil && d.resource.Name == kubernetes.Pods.Name {
		for i, p := range problems {
			if p.Namespace == d.row.Namespace && p.Name == d.row.Name {
				at = i
			}
		}
	}
	p := problems[(at+step+len(problems))%len(problems)]
	return m.openDetail(kubernetes.Pods, m.podRow(p).row)
}

// chosenOnDesk is what the cursor is on.
func (m Model) chosenOnDesk() (target, bool) {
	d := m.desk
	if d.detail != nil {
		return target{d.detail.resource, d.detail.row.Namespace, d.detail.row.Name}, true
	}
	r, ok := m.selectedRow()
	return target{d.resource(), r.row.Namespace, r.row.Name}, ok
}
