package app

import (
	"cmp"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const dataTimeout = 20 * time.Second

// dataView is the page of a data tool, such as Postgres. It covers the whole
// screen in both themes.
type dataView struct {
	seq            int // grows with each opened page, so late answers are ignored
	namespace, pod string
	cancel         context.CancelFunc
	ctx            context.Context

	db         kubernetes.Database
	login      tool.Login
	session    tool.Session // nil until we are connected
	connecting bool
	form       *loginForm // the user must log in
	err        error

	tab    int
	levels []*dataLevel // the open tab, then every row you opened
	detail *rowDetail   // one row, shown whole
	input  *textInput   // the query you are typing

	loadSeq int
	loading bool
}

// dataLevel is one table or value. Each remembers its own place, so Esc returns
// you to where you were.
type dataLevel struct {
	key, name string
	structure bool
	query     string // typed by the user
	find      textInput
	finding   bool
	sort      string
	desc      bool

	list   list
	column int // the highlighted one
	left   int // the first one on screen

	page     tool.Page
	known    bool // page has an answer
	loadErr  error
	extended bool       // we loaded more than the first part
	rows     []tool.Row // after find and sort
}

type rowDetail struct{ row, top int }

// textInput is one line of typed text.
type textInput struct{ text string }

func (i *textInput) key(msg tea.KeyPressMsg) bool {
	switch {
	case msg.String() == "backspace":
		letters := []rune(i.text)
		i.text = string(letters[:max(0, len(letters)-1)])
	case msg.String() == "ctrl+u":
		i.text = ""
	case msg.Text != "":
		i.text += msg.Text
	default:
		return false
	}
	return true
}

func (i *textInput) paste(text string) {
	i.text += strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r", ""), "\n", " "))
}

type loginForm struct {
	reason string
	names  []string
	fields []textInput
	at     int
}

const (
	passwordField = 1
	databaseField = 2
	portField     = 3
)

func (f *loginForm) login() tool.Login {
	return tool.Login{User: strings.TrimSpace(f.fields[0].text), Password: f.fields[passwordField].text, Database: strings.TrimSpace(f.fields[databaseField].text)}
}

type (
	dataFound struct {
		seq int
		db  kubernetes.Database
		err error
	}
	dataConnected struct {
		seq     int
		login   tool.Login // what we tried
		port    int        // where we got in, or 0
		session tool.Session
		err     error
	}
	dataLoaded struct {
		seq, loadSeq, offset int
		page                 tool.Page
		err                  error
	}
	dataTick struct{ seq, loadSeq int }
)

type openFunc = func(context.Context, tool.DialFunc, tool.Login) (tool.Session, error)

// openData opens the data page of a pod.
func (m *Model) openData(namespace, pod string) tea.Cmd {
	m.stopFinding()
	m.dataSeq++
	ctx, cancel := context.WithCancel(m.ctx)
	v := &dataView{seq: m.dataSeq, namespace: namespace, pod: pod, ctx: ctx, cancel: cancel, connecting: true}
	m.data = v
	source := m.source
	return func() tea.Msg {
		db, err := source.FindDatabase(ctx, namespace, pod)
		return dataFound{v.seq, db, err}
	}
}

func (m *Model) closeData() {
	m.data.cancel()
	if m.data.session != nil {
		m.data.session.Close()
	}
	m.data = nil
	m.refresh()
}

func (m Model) loginKey() string {
	return m.opts.Cluster + "/" + m.data.namespace + "/" + m.data.pod
}

func (m *Model) connectData(login tool.Login) tea.Cmd {
	v, source := m.data, m.source
	t, open := m.data.tool(), m.data.tool().Open
	if m.opts.OpenTool != nil {
		open = func(ctx context.Context, dial tool.DialFunc, login tool.Login) (tool.Session, error) {
			return m.opts.OpenTool(ctx, t.Name, dial, login)
		}
	}
	v.connecting, v.err = true, nil
	namespace, pod, db := v.namespace, v.pod, v.db
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(v.ctx, dataTimeout)
		defer cancel()
		if t.InsideScript != "" && login.Password == "" {
			if session, port := openInside(ctx, source, t, open, namespace, pod, db, login); session != nil {
				return dataConnected{seq: v.seq, login: session.Login(), port: port, session: session}
			}
		}
		login.Inside = false
		login.User = cmp.Or(login.User, t.DefaultUser)
		session, err := open(ctx, func(ctx context.Context) (net.Conn, error) {
			return source.DialPod(ctx, namespace, pod, db.Port)
		}, login)
		return dataConnected{v.seq, login, db.Port, session, err}
	}
}

// openInside goes in from inside the pod, which often needs no password.
// It returns nil if that isn't possible, and then we try the network port.
func openInside(ctx context.Context, source Source, t tool.Tool, open openFunc, namespace, pod string, db kubernetes.Database, login tool.Login) (tool.Session, int) {
	ctx, cancel := context.WithTimeout(ctx, dataTimeout/2)
	defer cancel()
	first, err := source.DialSocket(ctx, namespace, pod, db)
	if err != nil {
		return nil, 0
	}
	port := first.Port
	login.Inside = true
	login.User = cmp.Or(login.User, first.User, t.DefaultUser)
	login.Database = cmp.Or(login.Database, first.Name)
	session, err := open(ctx, func(ctx context.Context) (net.Conn, error) {
		if conn := first; conn != nil { // the one that told us the user
			first = nil
			return conn, nil
		}
		conn, err := source.DialSocket(ctx, namespace, pod, db)
		if err != nil {
			return nil, err // not conn, because an interface with a nil inside is not nil
		}
		return conn, nil
	}, login)
	if err != nil {
		if first != nil {
			first.Close()
		}
		return nil, 0
	}
	return session, port
}

// tool is what the server is. An unknown one has no Open, but we never get that far.
func (v *dataView) tool() tool.Tool {
	t, _ := tools.Named(v.db.Kind)
	return t
}

func (v *dataView) level() *dataLevel { return v.levels[len(v.levels)-1] }

func (v *dataView) openTab(tab int) {
	v.tab = (tab + len(v.session.Tabs())) % len(v.session.Tabs())
	v.levels, v.detail = []*dataLevel{{}}, nil
}

// load asks for the open page. Offset is more than 0 to add rows to it.
func (v *dataView) load(offset int, fresh bool) tea.Cmd {
	v.loadSeq++
	v.loading = true
	l := v.level()
	r := tool.Request{Tab: v.session.Tabs()[v.tab], Offset: offset, Fresh: fresh, Structure: l.structure, Query: l.query}
	for _, level := range v.levels[1:] {
		if level.key != "" {
			r.Path = append(r.Path, level.key)
		}
	}
	if l.page.FindOnServer || !l.known {
		r.Find = l.find.text
	}
	if l.page.SortOnServer {
		r.Sort, r.Desc = l.sort, l.desc
	}
	session, ctx, msg := v.session, v.ctx, dataLoaded{seq: v.seq, loadSeq: v.loadSeq, offset: offset}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, dataTimeout)
		defer cancel()
		msg.page, msg.err = session.Load(ctx, r)
		return msg
	}
}

// resume continues a page you come back to. A long table you scrolled through
// stays as it was, so you don't lose your place.
func (v *dataView) resume() tea.Cmd {
	if l := v.level(); !l.known || l.page.Refresh > 0 && !l.extended {
		return v.load(0, false)
	}
	v.loadSeq++ // whatever is still on its way was for the page you left
	v.loading = false
	return nil
}

func (m *Model) updateData(msg tea.Msg) tea.Cmd {
	v := m.data
	switch msg := msg.(type) {
	case dataFound:
		if v == nil || msg.seq != v.seq {
			return nil
		}
		if msg.err != nil {
			v.connecting, v.err = false, msg.err
			return nil
		}
		v.db = msg.db
		login, known := m.logins[m.loginKey()]
		if !known {
			login = tool.Login{User: msg.db.User, Database: msg.db.Name}
		}
		return m.connectData(login)

	case dataConnected:
		if v == nil || msg.seq != v.seq {
			if msg.session != nil {
				msg.session.Close() // you already left
			}
			return nil
		}
		v.connecting = false
		var needs *tool.LoginError
		switch {
		case errors.As(msg.err, &needs) && v.session == nil:
			reason := needs.Reason
			if msg.login.Password == "" {
				reason = "This server asks for a login: " + reason
			}
			v.askLogin(msg.login, reason)
			return nil
		case msg.err != nil && v.session != nil: // could not go to another database
			m.notice = oneLine(msg.err.Error())
			return nil
		case msg.err != nil:
			v.err, v.login = msg.err, msg.login
			if v.form != nil {
				v.form.reason, v.err = msg.err.Error(), nil
			}
			return nil
		}
		if msg.port > 0 { // now we know for sure
			v.db.Port, v.db.Source = msg.port, kubernetes.Set
		}
		moved := v.session != nil
		if moved {
			v.session.Close()
		}
		v.session, v.login, v.form = msg.session, msg.session.Login(), nil
		m.logins[m.loginKey()] = v.login // in memory only
		v.openTab(0)
		if moved { // straight to what is in this database
			v.openTab(max(0, slices.IndexFunc(v.session.Tabs(), func(name string) bool { return name == "Tables" || name == "Keys" })))
		}
		return v.load(0, false)

	case dataLoaded:
		if v == nil || msg.seq != v.seq || msg.loadSeq != v.loadSeq {
			return nil
		}
		v.loading = false
		l := v.level()
		next := func() tea.Cmd {
			if l.page.Refresh == 0 || l.extended {
				return nil
			}
			return tea.Tick(l.page.Refresh, func(time.Time) tea.Msg { return dataTick{msg.seq, msg.loadSeq} })
		}
		if l.loadErr = msg.err; msg.err != nil {
			return next() // keep the old answer on screen, and try again
		}
		if msg.offset > 0 {
			msg.page.Grid.Rows = append(slices.Clone(l.page.Grid.Rows), msg.page.Grid.Rows...)
			l.extended = true
		} else {
			l.extended = false
		}
		l.page, l.known = msg.page, true
		m.rebuildData()
		return next()

	case dataTick:
		if v != nil && msg.seq == v.seq && msg.loadSeq == v.loadSeq && v.session != nil {
			return v.load(0, false)
		}
	}
	return nil
}

func (v *dataView) askLogin(login tool.Login, reason string) {
	fields := v.tool().Login
	names := append(slices.Clone(fields[:]), "Port")
	v.form = &loginForm{reason: reason, names: names, at: passwordField,
		fields: []textInput{{login.User}, {""}, {login.Database}, {strconv.Itoa(v.db.Port)}}}
}

// rebuildData applies find and sort, and keeps the cursor on the same row.
func (m *Model) rebuildData() {
	l := m.data.level()
	old := ""
	if l.list.cursor < len(l.rows) {
		old = l.rows[l.list.cursor].Key
	}
	l.rows = l.page.Grid.Rows
	if !l.page.FindOnServer && l.find.text != "" {
		l.rows = filter(l.rows, l.find.text, func(r tool.Row) string { return strings.Join(r.Cells, " ") })
	}
	columns := l.page.Grid.Columns
	if i := slices.IndexFunc(columns, func(c tool.Column) bool { return c.Name == l.sort }); i >= 0 && !l.page.SortOnServer {
		l.rows = slices.Clone(l.rows)
		slices.SortStableFunc(l.rows, func(a, b tool.Row) int { return compareCells(a.Cells[i], b.Cells[i], columns[i].Kind, l.desc) })
	}
	l.column = max(0, min(l.column, len(columns)-1))
	at := l.list.cursor
	if old != "" {
		if i := slices.IndexFunc(l.rows, func(r tool.Row) bool { return r.Key == old }); i >= 0 {
			at = i
		}
	}
	l.list.moveTo(at, len(l.rows), m.dataRows())
}

// compareCells puts cells without a value last, in both directions.
func compareCells(a, b string, kind tool.Kind, desc bool) int {
	if a == tool.Null || b == tool.Null {
		return cmp.Compare(strings.Count(a, tool.Null), strings.Count(b, tool.Null))
	}
	order := strings.Compare(strings.ToLower(a), strings.ToLower(b))
	if kind != tool.Text {
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		order = cmp.Compare(x, y)
	}
	if desc {
		return -order
	}
	return order
}

func (m *Model) handlePaste(text string) {
	v := m.data
	switch {
	case m.change != nil && m.change.ask != "":
		m.change.input.paste(text)
	case m.paper != nil && m.paper.asking:
		m.paper.path.paste(text)
	case m.logs != nil && m.logs.save.asking:
		m.logs.save.path.paste(text)
	case v == nil:
	case v.form != nil && !v.connecting:
		v.form.fields[v.form.at].paste(text)
	case v.input != nil:
		v.input.paste(text)
	case v.session != nil && v.level().finding:
		v.level().find.paste(text)
		if !v.level().page.FindOnServer {
			m.rebuildData()
		}
	}
}

func (m *Model) handleDataKey(msg tea.KeyPressMsg) tea.Cmd {
	v, key := m.data, msg.String()
	switch {
	case v.form != nil:
		return m.formKey(msg)
	case v.input != nil:
		return m.queryKey(msg)
	case v.session == nil:
		switch key {
		case "q":
			return tea.Quit
		case "esc":
			m.closeData()
		case "r":
			if v.err != nil {
				m.closeData()
				return m.openData(v.namespace, v.pod)
			}
		case "c":
			if v.err != nil && v.db.Kind != "" {
				v.askLogin(v.login, "Could not connect: "+v.err.Error())
				v.err = nil
			}
		}
		return nil
	case v.detail != nil:
		return m.rowKey(key)
	}

	l := v.level()
	if l.finding {
		switch {
		case key == "enter":
			l.finding = false
			if l.page.FindOnServer {
				l.list = list{}
				return v.load(0, false)
			}
			return nil
		case key == "esc":
			return m.clearFind()
		case l.find.key(msg):
			if !l.page.FindOnServer {
				m.rebuildData()
			}
			return nil
		}
	}

	height := m.dataRows()
	switch key {
	case "q":
		return tea.Quit
	case "esc":
		switch {
		case l.find.text != "":
			return m.clearFind()
		case len(v.levels) > 1:
			v.levels = v.levels[:len(v.levels)-1]
			return v.resume()
		default:
			m.closeData()
		}
	case "tab", "shift+tab":
		step := 1
		if key == "shift+tab" {
			step = -1
		}
		v.openTab(v.tab + step)
		return v.load(0, false)
	case "r", "ctrl+r":
		return v.load(0, true)
	case "up", "k":
		return m.moveData(l.list.cursor-1, -1)
	case "down", "j":
		return m.moveData(l.list.cursor+1, 1)
	case "pgup":
		return m.moveData(l.list.cursor-height, -height)
	case "pgdown":
		return m.moveData(l.list.cursor+height, height)
	case "home", "g":
		return m.moveData(0, -1<<30)
	case "end", "G":
		return m.moveData(len(l.rows)-1, 1<<30)
	case "left", "h":
		if l.page.Text == "" {
			l.column = max(0, l.column-1)
		}
	case "right", "l":
		l.column = max(0, min(l.column+1, len(l.page.Grid.Columns)-1))
	case "/":
		if l.page.Text == "" {
			l.finding = true
		}
	case "s":
		if len(l.page.Grid.Columns) == 0 {
			return nil
		}
		column := l.page.Grid.Columns[l.column]
		if l.sort == column.Name {
			l.desc = !l.desc
		} else {
			l.sort, l.desc = column.Name, column.Kind != tool.Text // biggest first
		}
		if l.page.SortOnServer {
			l.list = list{}
			return v.load(0, false)
		}
		m.rebuildData()
		l.list.moveTo(0, len(l.rows), height)
	case "i":
		if l.page.HasStructure {
			l.structure = !l.structure
			l.list, l.column, l.left, l.sort, l.find, l.known, l.rows = list{}, 0, 0, "", textInput{}, false, nil
			return v.load(0, false)
		}
	case "e":
		if v.tool().CanQuery {
			v.input = &textInput{l.query}
		}
	case "y":
		if l.list.cursor < len(l.rows) && l.column < len(l.rows[l.list.cursor].Cells) {
			value := l.rows[l.list.cursor].Cells[l.column]
			m.notice = "copied"
			return tea.SetClipboard(strings.TrimPrefix(value, tool.Null))
		}
	case "enter":
		return m.openRow()
	}
	return nil
}

func (m *Model) clearFind() tea.Cmd {
	v, l := m.data, m.data.level()
	searched := l.page.FindOnServer && l.find.text != ""
	l.finding, l.find = false, textInput{}
	if searched {
		l.list = list{}
		return v.load(0, false)
	}
	m.rebuildData()
	return nil
}

// moveData moves the cursor, or scrolls a text. Near the end, it loads more.
func (m *Model) moveData(row, by int) tea.Cmd {
	v, l := m.data, m.data.level()
	if l.page.Text != "" {
		last := len(m.textLines(l.page.Text)) - m.dataRows()
		l.list.top = max(0, min(l.list.top+by, last))
		return nil
	}
	l.list.moveTo(row, len(l.rows), m.dataRows())
	if l.page.More && !v.loading && l.list.cursor >= len(l.rows)-10 {
		return v.load(len(l.page.Grid.Rows), false)
	}
	return nil
}

func (m *Model) openRow() tea.Cmd {
	v, l := m.data, m.data.level()
	if l.list.cursor >= len(l.rows) {
		return nil
	}
	row := l.rows[l.list.cursor]
	switch {
	case l.page.OpensDatabase:
		if v.connecting {
			return nil
		}
		login := v.login
		login.Database = row.Key
		return m.connectData(login)
	case l.page.CanOpen:
		v.levels = append(v.levels, &dataLevel{key: row.Key, name: cmp.Or(row.Name, row.Key)})
		return v.load(0, false)
	default:
		v.detail = &rowDetail{row: l.list.cursor}
		v.loadSeq++ // the table must not change while you read one row
		v.loading = false
	}
	return nil
}

// rowKey handles keys while one row is shown whole.
func (m *Model) rowKey(key string) tea.Cmd {
	v, l, d := m.data, m.data.level(), m.data.detail
	last := max(0, len(m.rowLines())-m.bodyRows())
	switch key {
	case "q":
		return tea.Quit
	case "esc", "enter":
		v.detail = nil
		return v.resume()
	case "up", "k":
		d.top = max(0, d.top-1)
	case "down", "j":
		d.top = min(last, d.top+1)
	case "pgup":
		d.top = max(0, d.top-m.bodyRows())
	case "pgdown":
		d.top = min(last, d.top+m.bodyRows())
	case "left", "h", "right", "l":
		step := 1
		if key == "left" || key == "h" {
			step = -1
		}
		l.list.moveTo(d.row+step, len(l.rows), m.dataRows())
		d.row, d.top = l.list.cursor, 0
	}
	return nil
}

func (m *Model) queryKey(msg tea.KeyPressMsg) tea.Cmd {
	v := m.data
	switch msg.String() {
	case "esc":
		v.input = nil
	case "enter":
		query := strings.TrimSpace(v.input.text)
		v.input = nil
		if query == "" {
			return nil
		}
		if l := v.level(); l.query != "" {
			*l = dataLevel{name: "query", query: query}
		} else {
			v.levels = append(v.levels, &dataLevel{name: "query", query: query})
		}
		return v.load(0, false)
	default:
		v.input.key(msg)
	}
	return nil
}

func (m *Model) formKey(msg tea.KeyPressMsg) tea.Cmd {
	v, f := m.data, m.data.form
	switch msg.String() {
	case "esc":
		m.closeData()
		return nil
	case "enter":
		if v.connecting {
			return nil
		}
		port, err := strconv.Atoi(strings.TrimSpace(f.fields[portField].text))
		if err != nil || port < 1 || port > 65535 {
			f.reason, f.at = "a port is a number from 1 to 65535, such as "+strconv.Itoa(v.db.Port), portField
			return nil
		}
		v.db.Port = port
		return m.connectData(f.login())
	case "tab", "down":
		f.at = (f.at + 1) % len(f.fields)
	case "shift+tab", "up":
		f.at = (f.at + len(f.fields) - 1) % len(f.fields)
	default:
		if !v.connecting {
			f.fields[f.at].key(msg)
		}
	}
	return nil
}
