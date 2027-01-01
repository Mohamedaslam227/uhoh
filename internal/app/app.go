// Package app is the terminal screen: what it remembers and how it changes.
package app

import (
	"context"
	"net"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/theme"
	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const loadTimeout = 15 * time.Second

// Source is anything we can show: a real cluster, or a fake in tests.
type Source interface {
	WatchPods(ctx context.Context, namespace string, out chan<- kubernetes.PodUpdate) error
	ListPods(ctx context.Context, namespace string) ([]kubernetes.Pod, error)

	List(ctx context.Context, r kubernetes.Resource, namespace string) (kubernetes.Table, error)
	YAML(ctx context.Context, r kubernetes.Resource, namespace, name string) (string, error)
	Events(ctx context.Context, namespace, name string) ([]kubernetes.Event, error)
	Warnings(ctx context.Context, namespace string) ([]kubernetes.Event, error)
	Usage(ctx context.Context) (kubernetes.Usage, error)
	DeploymentHistory(ctx context.Context, namespace, name string) ([]kubernetes.Revision, error)
	HelmHistory(ctx context.Context, namespace, name string) ([]kubernetes.Revision, error)

	Containers(ctx context.Context, namespace, pod string) ([]string, error)
	StreamLogs(ctx context.Context, q kubernetes.LogQuery, out kubernetes.LogOutput)
	PodsOf(ctx context.Context, r kubernetes.Resource, namespace, name string) ([]kubernetes.Pod, error)
	Connected(ctx context.Context, namespace, pod string) ([]kubernetes.Link, error)

	FindDatabase(ctx context.Context, namespace, pod string) (kubernetes.Database, error)
	Ports(ctx context.Context, namespace, pod string) ([]kubernetes.Port, error)
	AllResources(ctx context.Context) ([]kubernetes.Resource, error)

	// Only Apply changes the cluster, and only after you pressed y.
	Images(ctx context.Context, r kubernetes.Resource, namespace, name string) ([][2]string, error)
	Editable(ctx context.Context, r kubernetes.Resource, namespace, name string) (string, error)
	RollBack(ctx context.Context, namespace, name string, revision int) (kubernetes.Change, error)
	Preview(ctx context.Context, change kubernetes.Change) (kubernetes.Preview, error)
	Apply(ctx context.Context, change kubernetes.Change, p kubernetes.Preview) error

	DialPod(ctx context.Context, namespace, pod string, port int) (net.Conn, error)
	DialSocket(ctx context.Context, namespace, pod string, db kubernetes.Database) (*kubernetes.Socket, error)
}

// Options says what to open.
type Options struct {
	Cluster   string // the name to show
	Context   string // set only if the user chose a context other than the current one
	Namespace string // set only if the user wants one namespace
	Layout    string // how the screen is arranged, or "" for the standard one
	Colours   string // the name of a theme, or "" for the standard one
	Themes    []theme.Theme
	ReadOnly  bool // nothing in the cluster can be changed
	Quiet     bool // no sound when something starts to fail

	Contexts []string                     // clusters you can switch to
	Connect  func(string) (Source, error) // opens one of them
	// Save remembers what you chose for next time.
	Save func(layout, colours string, quiet bool) error
	// History keeps what you change. It may be nil.
	History History

	// OpenTool replaces how databases are opened, for tests and the demo.
	OpenTool func(context.Context, classify.Kind, tool.DialFunc, tool.Login) (tool.Session, error)
}

// page is one level of the screen. Enter goes one deeper, Esc goes back.
type page int

const (
	namespacesPage page = iota
	podsPage
	podPage
)

// Model is everything the screen remembers.
type Model struct {
	parent  context.Context // the whole program
	ctx     context.Context // this cluster
	cancel  context.CancelFunc
	session int // grows with each cluster switch, so late answers are ignored

	source Source
	opts   Options

	layout string // the name of one of the layouts
	desk   desk
	picker picker
	logs   *logView // the log page, or nil
	paper  *paper   // a page to read, or nil

	paperSeq int // grows with each one, so late answers are ignored
	logSeq   int

	change    *changeView // a change that waits for y, or nil
	changeSeq int
	laterSeq  int
	forwards  []*forward

	data    *dataView // the page of a database, or nil
	dataSeq int
	logins  map[string]tool.Login // that worked, until you quit. Never saved.
	help    bool
	notice  string // a message for the user, until the next key
	alerts  alerts
	quiet   bool

	page      page
	namespace string         // the open namespace
	opened    kubernetes.Pod // the open pod
	gone      bool           // the open pod no longer exists

	namespaces []namespace                 // problems first
	total      namespace                   // all of them added up
	pods       map[string][]kubernetes.Pod // by namespace, problems first

	// What the lists show now: everything, or only what matches the find text.
	shownNamespaces []namespace
	shownPods       []kubernetes.Pod
	finding         bool
	query           string

	// Each list remembers its own place, so Esc returns you to where you were.
	namespaceList, podList list

	updates  chan kubernetes.PodUpdate
	watching bool // live updates are on, so nobody needs to refresh
	loading  bool
	loadedAt time.Time
	err      error

	width, height int
	theme         styles
	colours       string // the name of the theme
	dark          bool   // the terminal's background
}

// podsLoaded is the message we receive when a load finishes.
type podsLoaded struct {
	session int
	pods    []kubernetes.Pod
	err     error
	at      time.Time
}

// podsChanged arrives from the watch, each time something changed.
type podsChanged struct {
	session int
	kubernetes.PodUpdate
}

// watchEnded means there will be no more live updates.
type watchEnded struct {
	session int
	err     error
}

func New(ctx context.Context, source Source, opts Options) Model {
	parent := ctx
	if _, already := source.(readOnly); opts.ReadOnly && !already {
		source = readOnly{source}
	}
	ctx, cancel := context.WithCancel(parent)
	m := Model{
		parent: parent, ctx: ctx, cancel: cancel, source: source, opts: opts,
		updates: make(chan kubernetes.PodUpdate),
		loading: true, watching: true,
		dark: true, layout: layoutNamed(opts.Layout).name, quiet: opts.Quiet, logins: map[string]tool.Login{},
	}
	m.useTheme(opts.Colours)
	m.desk.namespace = opts.Namespace
	if opts.Namespace != "" {
		m.page, m.namespace = podsPage, opts.Namespace
	}
	return m
}

// Run shows the screen until the user quits.
func Run(ctx context.Context, source Source, opts Options) error {
	// Everything the screen started stops when the screen closes.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err := tea.NewProgram(New(ctx, source, opts), tea.WithContext(ctx)).Run()
	return err
}

// Init runs once at the start.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.watch(), m.nextUpdate(), m.loadUsage(), m.findResources(), tea.RequestBackgroundColor)
}

// watch runs for as long as the screen is open.
func (m Model) watch() tea.Cmd {
	return func() tea.Msg {
		return watchEnded{m.session, m.source.WatchPods(m.ctx, m.opts.Namespace, m.updates)}
	}
}

// nextUpdate waits for one update. Update asks for the next one after each.
func (m Model) nextUpdate() tea.Cmd {
	return func() tea.Msg {
		select {
		case u := <-m.updates:
			return podsChanged{m.session, u}
		case <-m.ctx.Done():
			return nil
		}
	}
}

// load fetches pods once, for when live updates don't work. It runs in the
// background, so the screen never waits for the network.
func (m Model) load() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, loadTimeout)
		defer cancel()
		pods, err := m.source.ListPods(ctx, m.opts.Namespace)
		return podsLoaded{session: m.session, pods: pods, err: err, at: time.Now()}
	}
}

// Update receives every event and returns the changed model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.refresh()
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.useTheme(m.colours)
	case podsChanged:
		if msg.session != m.session {
			return m, nil // from the cluster we just left
		}
		m.showPods(podsLoaded{pods: msg.Pods, err: msg.Err, at: time.Now()})
		if msg.Err != nil {
			return m, m.nextUpdate()
		}
		return m, tea.Batch(m.nextUpdate(), m.alert(msg.Pods, time.Now()))
	case watchEnded:
		if m.ctx.Err() != nil || msg.session != m.session {
			return m, nil // we are quitting, or left that cluster
		}
		m.watching = false
		m.loading = true
		return m, m.load()
	case podsLoaded:
		if msg.session == m.session {
			m.showPods(msg)
			if msg.err == nil {
				return m, m.alert(msg.pods, msg.at)
			}
		}
	case tableLoaded:
		return m, m.showTable(msg)
	case tableTick:
		if msg.session == m.session && msg.seq == m.desk.seq {
			return m, m.loadTable()
		}
	case usageLoaded:
		return m, m.showUsage(msg)
	case usageTick:
		if msg.session == m.session && msg.seq == m.desk.usageSeq {
			return m, m.loadUsage()
		}
	case detailLoaded:
		m.showDetail(msg)
	case clusterOpened:
		return m.enterCluster(msg)
	case logOpened, logTick, logFound, logCounted, logSaved:
		return m, m.updateLogs(msg)
	case dataFound, dataConnected, dataLoaded, dataTick:
		return m, m.updateData(msg)
	case tea.PasteMsg:
		if v := m.logs; v != nil && v.typing {
			text := textInput{v.query}
			text.paste(msg.Content)
			return m, v.setQuery(text.text)
		}
		m.handlePaste(msg.Content)
	case then, previewed, applied:
		return m, m.updateChange(msg)
	case resourcesFound:
		if msg.session == m.session {
			m.desk.others = msg.resources
		}
	case notice:
		m.notice = string(msg)
	case reportReady:
		m.showReport(msg)
	case paperSaved:
		m.savedPaper(msg)
	case historyLoaded:
		m.showHistory(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// showPods replaces the list. If it failed, the last known list stays.
func (m *Model) showPods(msg podsLoaded) {
	m.loading = false
	m.err = msg.err
	if msg.err != nil && len(msg.pods) == 0 {
		return
	}
	if msg.err == nil || m.loadedAt.IsZero() {
		m.loadedAt = msg.at
	}

	m.group(msg.pods)
	m.refresh()
}
