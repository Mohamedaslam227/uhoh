package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// deskCluster is a fake cluster with one of everything.
type deskCluster struct{ fakeCluster }

func (deskCluster) List(_ context.Context, r kubernetes.Resource, _ string) (kubernetes.Table, error) {
	return kubernetes.Table{
		Columns: []kubernetes.Column{{Name: "Name"}, {Name: "Ready"}, {Name: "Images", Wide: true}},
		Rows: []kubernetes.Row{
			{Namespace: "shop", Name: r.Name + "-a", Cells: []string{r.Name + "-a", "1/1", "img:1"}},
			{Namespace: "shop", Name: r.Name + "-b", Cells: []string{r.Name + "-b", "0/2", "img:2"}},
		},
	}, nil
}
func (deskCluster) YAML(context.Context, kubernetes.Resource, string, string) (string, error) {
	return "kind: Deployment\n" + strings.Repeat("line: x\n", 100), nil
}
func (deskCluster) Events(_ context.Context, _, name string) ([]kubernetes.Event, error) {
	return []kubernetes.Event{{Object: "deployment/" + name, Reason: "Mine"}, {Object: "service/" + name, Reason: "NotMine"}}, nil
}
func (deskCluster) Warnings(context.Context, string) ([]kubernetes.Event, error) {
	return []kubernetes.Event{{Namespace: "shop", Object: "pod/worker", Reason: "BackOff", Message: "restarting", Last: time.Now()}}, nil
}
func (deskCluster) Usage(context.Context) (kubernetes.Usage, error) {
	return kubernetes.Usage{
		Nodes: []kubernetes.NodeUsage{{Name: "n1", Ready: true, Used: kubernetes.Amount{CPU: 500, Memory: 1 << 30}, Capacity: kubernetes.Amount{CPU: 1000, Memory: 4 << 30}}},
		Pods:  map[string]kubernetes.Amount{"shop/cart": {CPU: 5, Memory: 9 << 20}, "api/api-1": {CPU: 70, Memory: 1 << 20}},
	}, nil
}
func (deskCluster) DeploymentHistory(context.Context, string, string) ([]kubernetes.Revision, error) {
	return []kubernetes.Revision{{Number: 2, What: "shop:2", Current: true}, {Number: 1, What: "shop:1"}}, nil
}

// deskScreen gives a loaded workspace. It runs the background work right away.
func deskScreen(t *testing.T, opts Options, width, height int) Model {
	t.Helper()
	m := send(New(t.Context(), deskCluster{}, opts), tea.WindowSizeMsg{Width: width, Height: height})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	return send(m, m.loadUsage()())
}

// pressDesk presses one key and delivers the answers of the work it starts.
func pressDesk(m Model, keys ...string) Model {
	for _, key := range keys {
		msg := tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
		if code, ok := map[string]rune{"tab": tea.KeyTab}[key]; ok {
			msg = tea.KeyPressMsg{Code: code}
		} else if code, ok := special[key]; ok {
			msg = tea.KeyPressMsg{Code: code}
		}
		next, cmd := m.Update(msg)
		m = deliver(next.(Model), cmd)
	}
	return m
}

func deliver(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = deliver(m, c)
		}
	case nil:
	default:
		next, _ := m.Update(msg) // the follow-up is a timer, so it is not run
		m = next.(Model)
	}
	return m
}

func text(m Model) string { return ansi.Strip(m.draw()) }

func want(t *testing.T, m Model, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text(m), part) {
			t.Errorf("the screen does not show %q:\n%s", part, text(m))
			return
		}
	}
}

func TestOverview(t *testing.T) {
	m := deskScreen(t, Options{Cluster: "gke_p_z_prod"}, 120, 35)
	want(t, m, "50%", "0.5 of 1.0 cores", "1 of 1 ready", "shop/worker", "keeps crashing", "BackOff", "TOP CPU", "70m", "cluster prod")
	m = pressDesk(m, "enter")
	want(t, m, "Facts", "CrashLoopBackOff", "kubectl describe pod/worker -n shop")
}

func TestSidebarOpensEveryPlace(t *testing.T) {
	m := deskScreen(t, Options{}, 120, 40)
	for i, r := range kubernetes.Resources {
		m = pressDesk(m, "esc", "home")
		for range i + 1 {
			m = pressDesk(m, "down")
		}
		m = pressDesk(m, "enter")
		if m.desk.place != i+1 || m.desk.onSidebar {
			t.Fatalf("%s: place %d", r.Title, m.desk.place)
		}
		if i > 0 {
			want(t, m, r.Name+"-a", "0/2")
			if strings.Contains(text(m), "img:1") {
				t.Errorf("%s: a wide column is in the list", r.Title)
			}
		}
	}
}

func TestDetailTabs(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 120, 30), "esc", "down", "down", "enter", "enter")
	want(t, m, "deployments-a", "img:1")
	m = pressDesk(m, "tab")
	want(t, m, "revision 2", "shop:2", "kubectl rollout history deployment/deployments-a -n shop")
	m = pressDesk(m, "tab")
	want(t, m, "Mine")
	if strings.Contains(text(m), "NotMine") {
		t.Error("shows events of a service with the same name")
	}
	m = pressDesk(m, "tab")
	want(t, m, "kind: Deployment", "more lines")
	if m = pressDesk(m, "end"); strings.Contains(text(m), "more lines") {
		t.Error("end did not reach the last line")
	}
	if m = pressDesk(m, "esc"); m.desk.detail != nil {
		t.Error("esc did not close the item")
	}
}

func TestLateAnswersAreIgnored(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 120, 30), "esc", "down", "down", "enter")
	stale := tableLoaded{session: m.session, seq: m.desk.seq, table: kubernetes.Table{Columns: []kubernetes.Column{{Name: "Name"}}, Rows: []kubernetes.Row{{Name: "old", Cells: []string{"old"}}}}}
	m = send(pressDesk(m, "esc", "down", "enter"), stale)
	if strings.Contains(text(m), "old") {
		t.Error("shows the answer of a table that is no longer open")
	}
}

func TestSortPods(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 130, 30), "esc", "down", "enter")
	if m.desk.rows[0].row.Name != "worker" {
		t.Errorf("first is %s, want the failing worker", m.desk.rows[0].row.Name)
	}
	if m = pressDesk(m, "s"); m.desk.rows[0].row.Name != "api-1" {
		t.Errorf("by CPU, first is %s, want api-1", m.desk.rows[0].row.Name)
	}
	if m = pressDesk(m, "s"); m.desk.rows[0].row.Name != "cart" {
		t.Errorf("by memory, first is %s, want cart", m.desk.rows[0].row.Name)
	}
	want(t, m, "MEMORY↓", "9 Mi")
}

func TestGoToAnything(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 120, 30), ":", "o", "r", "d", "e", "r", "s", "enter")
	want(t, m, "orders-db", "Facts")

	m = pressDesk(m, "f", "a", "p", "i", "enter")
	if m.desk.namespace != "api" || m.desk.place != podsPlace || len(m.desk.rows) != 2 {
		t.Errorf("namespace %q, place %d, %d rows", m.desk.namespace, m.desk.place, len(m.desk.rows))
	}
	want(t, m, "kubectl get pods -n api")

	// q is a letter while you type, not quit.
	if m = pressDesk(m, ":", "q"); !m.picker.open || m.picker.query != "q" {
		t.Error("q must be typed into the box")
	}
}

func TestSwitchCluster(t *testing.T) {
	opened := ""
	opts := Options{Cluster: "dev", Contexts: []string{"dev", "prod", "gone"}, Connect: func(name string) (Source, error) {
		if name == "gone" {
			return nil, errors.New("context is broken")
		}
		opened = name
		return deskCluster{}, nil
	}}
	m := deskScreen(t, opts, 120, 30)
	m = pressDesk(m, "c", "g", "o", "n", "e", "enter")
	if m.opts.Cluster != "dev" {
		t.Error("left dev although the new cluster failed")
	}
	want(t, m, "context is broken")

	old := m
	next, cmd := pressDesk(m, "c", "p", "r", "o", "d").Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	next, _ = next.(Model).Update(cmd())
	m = next.(Model)
	if opened != "prod" || m.opts.Cluster != "prod" || len(m.namespaces) != 0 {
		t.Fatalf("opened %q, now in %q with %d namespaces", opened, m.opts.Cluster, len(m.namespaces))
	}
	if old.ctx.Err() == nil {
		t.Error("the old cluster is still running in the background")
	}
	if m = send(m, podsChanged{session: old.session, PodUpdate: kubernetes.PodUpdate{Pods: shop()}}); len(m.namespaces) != 0 {
		t.Error("shows pods of the old cluster")
	}
	want(t, m, "--context prod")
}

func TestSwitchTheme(t *testing.T) {
	saved := ""
	m := deskScreen(t, Options{Save: func(s, _ string, _ bool) error { saved = s; return nil }}, 120, 30)
	m = pressDesk(m, "t")
	if m.layout != MapLayout || saved != MapLayout {
		t.Errorf("theme %q, saved %q", m.layout, saved)
	}
	want(t, m, "3 namespaces")
	if m = pressDesk(m, "t"); m.layout != WorkspaceLayout || saved != WorkspaceLayout {
		t.Errorf("theme %q, saved %q", m.layout, saved)
	}
	want(t, m, "NEEDS ATTENTION")
}

func TestUsageNotAvailable(t *testing.T) {
	m := send(New(t.Context(), deskCluster{}, Options{}), tea.WindowSizeMsg{Width: 120, Height: 30})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	m = send(m, usageLoaded{err: errors.New("no metrics-server")})
	want(t, m, "not available", "no metrics-server", "shop/worker")
}

func TestWorkspaceAlwaysFits(t *testing.T) {
	for _, size := range [][2]int{{200, 60}, {120, 30}, {89, 24}, {60, 14}, {30, 8}, {12, 6}} {
		for _, keys := range [][]string{{}, {"?"}, {":"}, {"esc"}, {"esc", "down", "enter"}, {"esc", "end", "enter"}, {"enter"}, {"enter", "tab", "tab"}, {"/", "z"}} {
			m := pressDesk(deskScreen(t, Options{Cluster: strings.Repeat("cluster", 9)}, size[0], size[1]), keys...)
			lines := strings.Split(m.draw(), "\n")
			if len(lines) != size[1] {
				t.Errorf("%v %v: drew %d lines", size, keys, len(lines))
			}
			for _, line := range lines {
				if w := ansi.StringWidth(line); w != size[0] {
					t.Errorf("%v %v: line is %d wide: %q", size, keys, w, ansi.Strip(line))
				}
			}
		}
	}
}

func TestRowHealth(t *testing.T) {
	for _, tt := range []struct {
		columns, cells string
		want           health
	}{
		{"Name Ready", "a 1/1", healthy}, {"Name Ready", "a 1/3", warning}, {"Name Ready", "a 0/0", healthy},
		{"Name Desired Current Ready", "a 3 3 2", warning}, {"Name Desired Current Ready", "a 3 3 3", healthy},
		{"Name Status", "a Ready", healthy}, {"Name Status", "a NotReady", broken}, {"Name Status", "a Bound", healthy},
		{"Name Status", "a Pending", changing}, {"Name Status", "a failed", broken}, {"Name Type", "a Warning", warning},
	} {
		var columns []kubernetes.Column
		for _, c := range strings.Fields(tt.columns) {
			columns = append(columns, kubernetes.Column{Name: c})
		}
		if got := rowHealth(columns, kubernetes.Row{Cells: strings.Fields(tt.cells)}); got != tt.want {
			t.Errorf("%s / %s = %v, want %v", tt.columns, tt.cells, got, tt.want)
		}
	}
}

func BenchmarkDrawPods(b *testing.B) {
	m := New(b.Context(), deskCluster{}, Options{})
	m.width, m.height = 160, 50
	var pods []kubernetes.Pod
	for i := range 5000 {
		pods = append(pods, pod(fmt.Sprintf("ns-%d", i%50), fmt.Sprintf("pod-%d", i), "Running"))
	}
	m.showPods(podsLoaded{pods: pods})
	m.openPlace(podsPlace)
	for b.Loop() {
		m.draw()
	}
}

func (deskCluster) Connected(context.Context, string, string) ([]kubernetes.Link, error) {
	return []kubernetes.Link{{Group: "Managed by", Name: "deployment/shop"}, {Group: "Needs", Name: "configmap/gone", Note: "does not exist", Missing: true}}, nil
}

func TestPodShowsWhatItIsConnectedTo(t *testing.T) {
	m := pressDesk(deskScreen(t, Options{}, 120, 30), "enter", "tab")
	want(t, m, "MANAGED BY", "deployment/shop", "✗ configmap/gone  does not exist")
}

func TestLogoIsOnEveryWideScreen(t *testing.T) {
	m := deskScreen(t, Options{}, 120, 30)
	want(t, m, logo[0], logo[1])
	narrow := deskScreen(t, Options{}, 80, 30)
	if strings.Contains(text(narrow), logo[1]) {
		t.Error("the logo takes room on a narrow screen")
	}
	want(t, narrow, "uhoh")
}
