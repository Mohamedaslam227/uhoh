package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

type dataCluster struct{ deskCluster }

func (dataCluster) FindDatabase(context.Context, string, string) (kubernetes.Database, error) {
	return kubernetes.Database{Kind: "postgres", Port: 5432, User: "shop"}, nil
}

// DialSocket fails, as in a pod where psql needs a password too.
func (dataCluster) DialSocket(context.Context, string, string, kubernetes.Database) (*kubernetes.Socket, error) {
	return nil, errors.New("no socket")
}

// socketCluster has a Postgres that trusts psql in its own pod.
type socketCluster struct{ dataCluster }

func (socketCluster) DialSocket(context.Context, string, string, kubernetes.Database) (*kubernetes.Socket, error) {
	ours, _ := net.Pipe()
	return &kubernetes.Socket{Conn: ours, User: "accounts_app", Name: "accounts", Port: 5433}, nil
}

// fakeTool remembers what the screen asked for.
type fakeTool struct {
	login    tool.Login
	database string
	asked    []tool.Request
	fail     error
	closed   bool
}

func (f *fakeTool) Title() string     { return "FakeSQL 1" }
func (f *fakeTool) Login() tool.Login { return f.login }
func (f *fakeTool) Tabs() []string    { return []string{"Overview", "Tables", "Databases"} }
func (f *fakeTool) Close()            { f.closed = true }
func (f *fakeTool) Load(_ context.Context, r tool.Request) (tool.Page, error) {
	f.asked = append(f.asked, r)
	if f.fail != nil {
		return tool.Page{}, f.fail
	}
	grid := func(names ...string) tool.Grid {
		g := tool.Grid{}
		for _, n := range names {
			g.Columns = append(g.Columns, tool.Column{Name: n})
		}
		return g
	}
	switch {
	case r.Query != "":
		p := tool.Page{Grid: grid("answer")}
		p.Grid.Rows = []tool.Row{{Cells: []string{"42"}}}
		return p, nil
	case r.Tab == "Databases":
		p := tool.Page{Grid: grid("name"), CanOpen: true, OpensDatabase: true}
		p.Grid.Rows = []tool.Row{{Key: "other", Cells: []string{"other"}}}
		return p, nil
	case len(r.Path) > 0:
		p := tool.Page{Grid: grid("id", "note", "data"), HasStructure: true, SortOnServer: true, FindOnServer: true, More: r.Offset < 200}
		for i := range 100 {
			p.Grid.Rows = append(p.Grid.Rows, tool.Row{Cells: []string{fmt.Sprint("row-", r.Offset+i), tool.Null, "{\"a\":\x1b[31m\"evil\"}"}})
		}
		return p, nil
	case r.Tab == "Tables":
		p := tool.Page{Grid: grid("NAME", "ROWS"), CanOpen: true, Refresh: time.Second}
		p.Grid.Columns[1].Kind = tool.Count
		p.Grid.Rows = []tool.Row{{Key: "k1", Name: "orders", Cells: []string{"orders", "9"}}, {Key: "k2", Cells: []string{"users", "18204"}}, {Key: "k3", Cells: []string{"views", tool.Null}}}
		return p, nil
	}
	return tool.Page{Gauges: []tool.Gauge{{Name: "Memory", Full: 0.95, Words: "full"}}, Problems: []string{"memory is nearly full"}}, nil
}

// openDataScreen opens the postgres pod. The server accepts only the password "right".
func openDataScreen(t *testing.T, layout string, needsPassword bool) (Model, *[]*fakeTool, *[]tool.Login) {
	t.Helper()
	return openDataOf(t, dataCluster{}, layout, needsPassword)
}

func openDataOf(t *testing.T, source Source, layout string, needsPassword bool) (Model, *[]*fakeTool, *[]tool.Login) {
	t.Helper()
	sessions, logins := &[]*fakeTool{}, &[]tool.Login{}
	opts := Options{Layout: layout, Cluster: "test", OpenTool: func(_ context.Context, _ classify.Kind, _ tool.DialFunc, login tool.Login) (tool.Session, error) {
		*logins = append(*logins, login)
		if needsPassword && login.Password != "right" && !login.Inside {
			return nil, &tool.LoginError{Reason: "password refused"}
		}
		s := &fakeTool{login: login, database: login.Database}
		*sessions = append(*sessions, s)
		return s, nil
	}}
	db := pod("data", "db-0", "Running")
	db.Kind, db.Ready = "postgres", "1/1"
	m := send(New(t.Context(), source, opts), tea.WindowSizeMsg{Width: 120, Height: 30})
	m = send(m, podsLoaded{pods: []kubernetes.Pod{db}, at: time.Now()})
	if layout == WorkspaceLayout {
		m = run(m, m.goToForTest(placeOf("Databases")))
	} else {
		m = pressAll(m, "enter")
	}
	return pressAll(m, "enter"), sessions, logins
}

func (m *Model) goToForTest(place int) tea.Cmd { return m.goTo(place) }

// run delivers every answer of the work, also of the work that follows from it.
// Timers are left out.
func run(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = run(m, c)
			}
			return m
		}
		next, more := m.Update(msg)
		return run(next.(Model), more)
	case <-time.After(100 * time.Millisecond):
		return m
	}
}

func pressAll(m Model, keys ...string) Model {
	for _, key := range keys {
		msg := tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
		if key == "tab" {
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		} else if code, ok := special[key]; ok {
			msg = tea.KeyPressMsg{Code: code}
		}
		next, cmd := m.Update(msg)
		m = run(next.(Model), cmd)
	}
	return m
}

func TestDataOpensWithoutAPassword(t *testing.T) {
	for _, layout := range []string{WorkspaceLayout, MapLayout} {
		m, sessions, logins := openDataScreen(t, layout, false)
		want(t, m, "FakeSQL 1", "connected", "db-0", "memory is nearly full", "95%")
		if first := (*logins)[0]; first != (tool.Login{User: "shop"}) {
			t.Errorf("%s: logged in as %+v", layout, first)
		}
		if m = pressAll(m, "esc"); m.data != nil || !(*sessions)[0].closed {
			t.Errorf("%s: esc did not close the connection", layout)
		}
	}
}

func TestDataAsksForThePassword(t *testing.T) {
	m, _, logins := openDataScreen(t, WorkspaceLayout, true)
	want(t, m, "needs a login", "password refused", "shop", "never saved")
	m = pressAll(m, "w", "r", "o", "n", "g")
	want(t, m, "•••••")
	if strings.Contains(m.draw(), "wrong") {
		t.Error("the password is visible")
	}
	m = pressAll(m, "enter")
	want(t, m, "password refused")

	next, _ := m.Update(tea.PasteMsg{Content: "right\n"}) // most people paste it
	m = pressAll(next.(Model), "enter")
	want(t, m, "FakeSQL 1")

	// Coming back does not ask again, until you quit.
	m = pressAll(m, "esc", "enter")
	want(t, m, "FakeSQL 1")
	if last := (*logins)[len(*logins)-1]; last.Password != "right" {
		t.Errorf("logged in with %+v", last)
	}
}

// The password is only for the outside, so nobody is asked.
func TestDataGoesInThroughTheSocket(t *testing.T) {
	m, _, logins := openDataOf(t, socketCluster{}, WorkspaceLayout, true)
	want(t, m, "FakeSQL 1", "database accounts", "port 5433")
	if len(*logins) != 1 || (*logins)[0] != (tool.Login{User: "shop", Database: "accounts", Inside: true}) {
		t.Errorf("logins: %+v", *logins)
	}
}

func TestDatabasesShowTheirPort(t *testing.T) {
	m := send(New(t.Context(), dataCluster{}, Options{}), tea.WindowSizeMsg{Width: 120, Height: 30})
	db := pod("data", "bus-0", "Running")
	db.Kind, db.Ready, db.Port = "redis", "1/1", "16379"
	m = send(m, podsLoaded{pods: []kubernetes.Pod{db}, at: time.Now()})
	m = run(m, m.goToForTest(placeOf("Databases")))
	want(t, m, "TYPE", "PORT", "redis", "16379")
	want(t, pressAll(m, "p"), "Port", "16379")
}

func TestDataPortCanBeTyped(t *testing.T) {
	m, _, _ := openDataScreen(t, WorkspaceLayout, true)
	want(t, m, "Port", "5432")
	m = pressAll(m, "r", "i", "g", "h", "t", "tab", "tab", "x", "enter")
	want(t, m, "a port is a number")
	for range 5 {
		m = pressAll(m, "backspace")
	}
	m = pressAll(m, "7", "0", "enter")
	want(t, m, "FakeSQL 1")
	if m.data.db.Port != 70 {
		t.Errorf("port %d", m.data.db.Port)
	}
}

func TestDataTables(t *testing.T) {
	m, sessions, _ := openDataScreen(t, WorkspaceLayout, false)
	s := (*sessions)[0]
	last := func() tool.Request { return s.asked[len(s.asked)-1] }
	m = pressAll(m, "tab")
	want(t, m, "orders", "18,204")

	m = pressAll(m, "right", "s") // biggest first, and rows without a value last
	if rows := m.data.level().rows; rows[0].Key != "k2" || rows[2].Key != "k3" {
		t.Errorf("sorted: %+v", rows)
	}
	want(t, m, "ROWS↓")
	m = pressAll(m, "/", "o", "r", "d")
	if len(m.data.level().rows) != 1 {
		t.Error("find did not filter")
	}

	m = pressAll(m, "enter", "enter") // stop typing, then open
	want(t, m, "Tables › orders", "row-0", "null")
	if !slices.Equal(last().Path, []string{"k1"}) {
		t.Errorf("asked for %+v", last())
	}
	if strings.Contains(m.draw(), "\x1b[31m\"evil") {
		t.Error("a value can control the terminal")
	}

	m = pressAll(m, "end") // loads the next part
	if n := len(m.data.level().rows); n != 200 || last().Offset != 100 {
		t.Errorf("%d rows after end, offset %d", n, last().Offset)
	}
	want(t, m, "row-99", "100 of 200 loaded, more below")
	m = pressAll(m, "enter")
	want(t, m, "ROW 100 of 200", `{"a":[31m"evil"}`)
	want(t, pressAll(m, "right"), "ROW 101 of 200", "row-100")
	m = pressAll(m, "esc")
	if m.data.level().list.cursor != 100 || len(m.data.level().rows) != 200 {
		t.Error("lost the place in the table")
	}

	m = pressAll(m, "s")
	if last().Sort != "id" || last().Offset != 0 {
		t.Errorf("sort asked %+v", last())
	}
	before := len(s.asked)
	m = pressAll(m, "/", "x", "y")
	if len(s.asked) != before {
		t.Error("searched on every letter, which is heavy for a big table")
	}
	m = pressAll(m, "enter")
	if last().Find != "xy" {
		t.Errorf("find asked %+v", last())
	}
	m = pressAll(m, "esc", "i")
	if !last().Structure || last().Find != "" {
		t.Errorf("structure asked %+v", last())
	}
	m = pressAll(m, "e", "s", "e", "l", "enter")
	want(t, m, "42")
	if last().Query != "sel" {
		t.Errorf("query asked %+v", last())
	}
}

func TestDataOtherDatabase(t *testing.T) {
	m, sessions, _ := openDataScreen(t, WorkspaceLayout, false)
	m = pressAll(m, "tab", "tab", "enter")
	if len(*sessions) != 2 || !(*sessions)[0].closed || (*sessions)[1].database != "other" {
		t.Fatalf("sessions: %+v", *sessions)
	}
	want(t, m, "database other", "orders")
}

func TestDataKeepsTheOldAnswerWhenTheServerFails(t *testing.T) {
	m, sessions, _ := openDataScreen(t, WorkspaceLayout, false)
	m = pressAll(m, "tab")
	(*sessions)[0].fail = errors.New("connection lost")
	m = pressAll(m, "r")
	want(t, m, "orders", "connection lost", "no answer")
}

func TestDataAlwaysFits(t *testing.T) {
	m, _, _ := openDataScreen(t, WorkspaceLayout, false)
	for _, keys := range [][]string{nil, {"tab"}, {"enter"}, {"right", "right"}, {"enter"}, {"esc", "e", "x"}} {
		m = pressAll(m, keys...)
		for _, size := range [][2]int{{4, 1}, {5, 3}, {12, 6}, {40, 10}, {200, 60}} {
			m = send(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			lines := strings.Split(m.draw(), "\n")
			for _, line := range lines {
				if w := ansi.StringWidth(line); len(lines) != size[1] || w != size[0] {
					t.Errorf("%v %v: %d lines, one is %d wide", keys, size, len(lines), w)
					break
				}
			}
		}
	}
}

func TestDatabasesPlaceShowsOnlyDatabases(t *testing.T) {
	m := deskScreen(t, Options{}, 120, 40)
	m = run(m, m.goToForTest(placeOf("Databases")))
	for _, r := range m.desk.rows {
		if r.kind == classify.App {
			t.Errorf("%s is not a database", r.row.Name)
		}
	}
	want(t, m, "Databases")
}

func TestCellText(t *testing.T) {
	for _, tt := range []struct {
		value string
		kind  tool.Kind
		want  string
	}{
		{"18204", tool.Count, "18,204"}, {"999", tool.Count, "999"}, {"-1000", tool.Count, "-1,000"}, {"1234567", tool.Count, "1,234,567"},
		{"1536", tool.Bytes, "1.5 KB"}, {"12", tool.Bytes, "12 B"}, {"0.0021", tool.Seconds, "2.1ms"}, {"95", tool.Seconds, "1m35s"},
		{"200000", tool.Seconds, "2d7h"}, {tool.Null, tool.Count, "-"}, {"a\nb\x1b[1m", tool.Text, "a b[1m"}, {"1.50", tool.Number, "1.50"},
	} {
		if got := cellText(tt.value, tt.kind, "-"); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.value, got, tt.want)
		}
	}
}
