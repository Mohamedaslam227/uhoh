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

type fakeCluster struct{ Source }

func (fakeCluster) ListPods(context.Context, string) ([]kubernetes.Pod, error) { return nil, nil }

func (fakeCluster) WatchPods(ctx context.Context, _ string, _ chan<- kubernetes.PodUpdate) error {
	<-ctx.Done()
	return ctx.Err()
}

func pod(namespace, name, state string) kubernetes.Pod {
	p := kubernetes.Pod{Namespace: namespace, Name: name, State: state, Ready: "1/1", Kind: "app"}
	if state != "Running" {
		p.Ready = "0/1"
	}
	return p
}

func manyPods(namespace string, n int) []kubernetes.Pod {
	pods := make([]kubernetes.Pod, n)
	for i := range pods {
		pods[i] = pod(namespace, fmt.Sprintf("pod-%02d", i), "Running")
	}
	return pods
}

func shop() []kubernetes.Pod {
	return []kubernetes.Pod{
		pod("web", "web-1", "Running"),
		pod("api", "api-2", "Running"),
		pod("shop", "cart", "Running"),
		pod("api", "api-1", "Running"),
		pod("shop", "orders-db", "Running"),
		pod("shop", "worker", "CrashLoopBackOff"),
	}
}

// screen gives a loaded screen that shows 6 pods at a time.
func screen(t *testing.T, opts Options, pods []kubernetes.Pod) Model {
	t.Helper()
	opts.Layout = MapLayout
	m := send(New(t.Context(), fakeCluster{}, opts), tea.WindowSizeMsg{Width: 100, Height: 16})
	return send(m, podsLoaded{pods: pods, at: time.Now()})
}

func send(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

var special = map[string]rune{
	"up": tea.KeyUp, "down": tea.KeyDown, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome,
	"end": tea.KeyEnd, "left": tea.KeyLeft, "right": tea.KeyRight, "enter": tea.KeyEnter, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
}

// press sends keys. Anything that isn't a special key is typed letter by letter.
func press(m Model, keys ...string) Model {
	for _, key := range keys {
		if code, ok := special[key]; ok {
			m = send(m, tea.KeyPressMsg{Code: code})
			continue
		}
		for _, r := range key {
			m = send(m, tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	return m
}

func TestMovingTheCursor(t *testing.T) {
	tests := []struct {
		keys string
		want int
	}{
		{"down", 1}, {"down down up", 1}, {"up", 0}, {"end", 29}, {"end down", 29},
		{"end home", 0}, {"pgdown", 6}, {"pgdown pgdown pgup", 6}, {"j j k", 1}, {"G", 29}, {"G g", 0},
	}
	for _, tt := range tests {
		m := press(screen(t, Options{Namespace: "shop"}, manyPods("shop", 30)), strings.Fields(tt.keys)...)
		if m.podList.cursor != tt.want {
			t.Errorf("%s: cursor = %d, want %d", tt.keys, m.podList.cursor, tt.want)
		}
		if !strings.Contains(m.draw(), "▌") {
			t.Errorf("%s: the cursor is off screen", tt.keys)
		}
	}
}

func TestOpenAndBack(t *testing.T) {
	m := screen(t, Options{}, shop())
	if m.page != namespacesPage || len(m.shownNamespaces) != 3 {
		t.Fatalf("want 3 namespaces first, got page %d with %d", m.page, len(m.shownNamespaces))
	}
	if m.shownNamespaces[0].name != "shop" || m.shownNamespaces[1].name != "api" {
		t.Errorf("want shop first because it has a problem, then api: %+v", m.shownNamespaces)
	}

	m = press(m, "right", "enter")
	if m.page != podsPage || m.namespace != "api" || len(m.shownPods) != 2 {
		t.Fatalf("enter: page %d, namespace %q, %d pods", m.page, m.namespace, len(m.shownPods))
	}
	m = press(m, "enter")
	if m.page != podPage || m.opened.Name != "api-1" {
		t.Fatalf("second enter: page %d, pod %q", m.page, m.opened.Name)
	}
	if m = press(m, "down"); m.opened.Name != "api-2" {
		t.Errorf("down on a pod page opened %q, want api-2", m.opened.Name)
	}
	m = press(m, "esc", "esc")
	if n, _ := m.selectedNamespace(); m.page != namespacesPage || n.name != "api" {
		t.Errorf("esc did not return to api: page %d, %q", m.page, n.name)
	}
	if m = press(m, "esc"); m.page != namespacesPage {
		t.Error("esc on the first page must do nothing")
	}
}

func TestOneNamespaceStartsAtItsPods(t *testing.T) {
	m := press(screen(t, Options{Namespace: "shop"}, manyPods("shop", 3)), "esc")
	if m.page != podsPage || len(m.shownPods) != 3 {
		t.Errorf("page %d with %d pods, want the 3 pods", m.page, len(m.shownPods))
	}
}

func TestFind(t *testing.T) {
	m := press(screen(t, Options{}, shop()), "/", "AP")
	if len(m.shownNamespaces) != 1 || m.shownNamespaces[0].name != "api" {
		t.Fatalf("/AP shows %+v, want only api", m.shownNamespaces)
	}
	if m = press(m, "backspace", "backspace"); len(m.shownNamespaces) != 3 {
		t.Errorf("empty find text shows %d namespaces, want 3", len(m.shownNamespaces))
	}

	m = press(m, "sh", "enter", "/", "db ord")
	if len(m.shownPods) != 1 || m.shownPods[0].Name != "orders-db" {
		t.Fatalf("words in any order: got %+v, want orders-db", m.shownPods)
	}
	if m = press(m, "q"); m.query != "db ordq" || len(m.shownPods) != 0 {
		t.Errorf("q must be typed, not quit: %q with %d pods", m.query, len(m.shownPods))
	}
	if m = press(m, "esc"); m.finding || m.page != podsPage || len(m.shownPods) != 3 {
		t.Error("the first esc must only clear the find text")
	}
}

func TestLiveChanges(t *testing.T) {
	m := press(screen(t, Options{}, shop()), "enter", "end") // shop › orders-db
	pods := shop()
	pods[2].State = "Error" // cart now fails and moves up
	m = send(m, podsLoaded{pods: pods})
	if p, _ := m.selectedPod(); p.Name != "orders-db" {
		t.Errorf("the cursor moved to %q, want it to stay on orders-db", p.Name)
	}

	m = send(press(m, "enter"), podsLoaded{pods: pods[:4]}) // orders-db is deleted
	if !m.gone || !strings.Contains(m.draw(), "no longer exists") {
		t.Error("an open pod that was deleted must say so")
	}
}

func TestFailedRefreshKeepsOldPods(t *testing.T) {
	m := send(screen(t, Options{}, shop()), podsLoaded{err: errors.New("network down")})
	if len(m.namespaces) != 3 || !strings.Contains(m.draw(), "network down") {
		t.Error("want the old namespaces and the reason")
	}
}

func TestFallsBackWhenTheWatchEnds(t *testing.T) {
	next, cmd := screen(t, Options{}, shop()).Update(watchEnded{err: errors.New("no watch")})
	if next.(Model).watching || cmd == nil {
		t.Error("want live updates off and a normal load started")
	}
}

func TestKeysOnAnEmptyCluster(t *testing.T) {
	m := press(screen(t, Options{}, nil), "down", "end", "pgdown", "enter", "/", "x", "enter", "esc", "esc")
	if m.page != namespacesPage || !strings.Contains(m.draw(), "No pods") {
		t.Errorf("page %d:\n%s", m.page, ansi.Strip(m.draw()))
	}
}

func TestScreenAlwaysFits(t *testing.T) {
	pods := append(shop(), pod("shop", strings.Repeat("very-long-name-", 15), "ContainerStatusUnknown"))
	pods = append(pods, manyPods(strings.Repeat("long-namespace-", 4), 40)...)
	for _, size := range [][2]int{{200, 50}, {100, 16}, {80, 24}, {60, 12}, {30, 8}} {
		for _, keys := range [][]string{{}, {"/", strings.Repeat("find", 60)}, {"enter"}, {"enter", "end"}, {"enter", "enter"}, {"end", "enter"}} {
			m := press(send(screen(t, Options{Cluster: "gke_p_z_c"}, pods), tea.WindowSizeMsg{Width: size[0], Height: size[1]}), keys...)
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

func TestMapMovesInTwoDirections(t *testing.T) {
	var pods []kubernetes.Pod
	for i := range 8 { // 3 columns: 3 + 3 + 2 tiles
		pods = append(pods, pod(fmt.Sprintf("ns-%d", i), "p", "Running"))
	}
	for keys, want := range map[string]int{
		"right": 1, "right down": 4, "down down": 6, "right right down down": 7, "right down up": 1,
		"up": 0, "left": 0, "end": 7, "end right": 7, "end home": 0, "l j": 4, "pgdown pgdown": 6,
	} {
		m := press(screen(t, Options{}, pods), strings.Fields(keys)...)
		if m.namespaceList.cursor != want {
			t.Errorf("%s: tile %d, want %d", keys, m.namespaceList.cursor, want)
		}
		if !strings.Contains(m.draw(), "▌") {
			t.Errorf("%s: the tile is off screen", keys)
		}
	}
}

func TestMapCountsEveryPod(t *testing.T) {
	for _, n := range []int{1, 23, 24, 72, 73, 80, 99, 100, 101, 172, 173, 1000, 1070, 5000} {
		m := send(screen(t, Options{}, manyPods("big", n)), tea.WindowSizeMsg{Width: 28, Height: 30})
		text := strings.Join(m.drawMap(), "\n")
		shown, hidden := strings.Count(text, "■"), 0
		if _, more, ok := strings.Cut(ansi.Strip(text), "+"); ok {
			fmt.Sscan(more, &hidden)
		}
		if shown+hidden != n {
			t.Errorf("%d pods: drew %d blocks and +%d", n, shown, hidden)
		}
	}
}

func TestSaysHowManyAreBelow(t *testing.T) {
	m := screen(t, Options{Namespace: "shop"}, manyPods("shop", 30)) // shows 6
	if n := m.below(); n != 24 {
		t.Errorf("pods below = %d, want 24", n)
	}
	if n := press(m, "end").below(); n != 0 {
		t.Errorf("at the end: %d below, want 0", n)
	}
	var pods []kubernetes.Pod
	for i := range 20 { // 3 columns, and 3 rows of tiles fit in 9 lines
		pods = append(pods, pod(fmt.Sprintf("ns-%02d", i), "p", "Running"))
	}
	m = screen(t, Options{}, pods)
	if n := m.below(); n != 11 {
		t.Errorf("namespaces below = %d, want 11", n)
	}
	if n := press(m, "end").below(); n != 0 {
		t.Errorf("at the end of the map: %d below, want 0", n)
	}
}

func TestNextProblem(t *testing.T) {
	pods := append(shop(), pod("web", "web-2", "ImagePullBackOff"), pod("shop", "zeta", "Error"))
	m := screen(t, Options{}, pods)
	var visited []string
	for range 4 {
		m = press(m, "n")
		p, _ := m.selectedPod()
		visited = append(visited, p.Namespace+"/"+p.Name)
	}
	want := "shop/worker shop/zeta web/web-2 shop/worker"
	if got := strings.Join(visited, " "); got != want {
		t.Errorf("n visited %s, want %s", got, want)
	}
	m = press(m, "N")
	if p, _ := m.selectedPod(); p.Name != "web-2" {
		t.Errorf("N went to %s, want web-2", p.Name)
	}
	m = press(m, "esc")
	if n, _ := m.selectedNamespace(); m.page != namespacesPage || n.name != "web" {
		t.Errorf("esc went to %q, want web on the map", n.name)
	}
	if m = press(screen(t, Options{}, manyPods("ok", 3)), "n"); m.page != namespacesPage {
		t.Error("n without problems must do nothing")
	}
}

func TestHeadline(t *testing.T) {
	m := screen(t, Options{}, manyPods("ok", 3))
	if s := ansi.Strip(m.headline(false)); !strings.Contains(s, "all good") {
		t.Errorf("healthy: %q", s)
	}
	if s := ansi.Strip(screen(t, Options{}, shop()).headline(false)); !strings.Contains(s, "uhoh") || !strings.Contains(s, "1 failing") {
		t.Errorf("failing: %q", s)
	}
	m = send(m, podsLoaded{err: errors.New("network down")})
	if s := ansi.Strip(m.headline(false)); strings.Contains(s, "all good") {
		t.Errorf("without a connection we can't say all good: %q", s)
	}
}

func TestDescribe(t *testing.T) {
	for _, tt := range []struct {
		state, ready string
		restarts     int
		want         string
	}{
		{"Running", "1/1", 0, "running"},
		{"Running", "1/1", 7, "running, restarted 7 times"},
		{"Running", "0/1", 1, "running, but not ready, restarted once"},
		{"OOMKilled", "0/1", 0, "ran out of memory"},
		{"Init:1/3", "0/1", 0, "setting up, 1/3 steps done"},
		{"Init:CrashLoopBackOff", "0/1", 0, "setup: keeps crashing and restarting"},
		{"SomethingNew", "0/1", 0, "SomethingNew"},
	} {
		if got := describe(kubernetes.Pod{State: tt.state, Ready: tt.ready, Restarts: tt.restarts}); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.state, got, tt.want)
		}
	}
}

func TestShortName(t *testing.T) {
	for full, want := range map[string]string{
		"gke_my-project_us-east1-b_prod":                  "prod",
		"arn:aws:eks:us-east-1:123456789012:cluster/prod": "prod",
		"my_own_cluster_name":                             "my_own_cluster_name",
		"minikube":                                        "minikube",
	} {
		if got := shortName(full); got != want {
			t.Errorf("shortName(%q) = %q, want %q", full, got, want)
		}
	}
}

func TestHealthOf(t *testing.T) {
	tests := []struct {
		state, ready string
		want         health
	}{
		{"Running", "1/1", healthy},
		{"Running", "0/1", warning},
		{"Completed", "0/1", healthy},
		{"ContainerCreating", "0/1", changing},
		{"Init:1/3", "0/1", changing},
		{"Init:Error", "0/1", broken},
		{"CrashLoopBackOff", "0/1", broken},
		{"OOMKilled", "0/1", broken},
	}
	for _, tt := range tests {
		if got := healthOf(kubernetes.Pod{State: tt.state, Ready: tt.ready}); got != tt.want {
			t.Errorf("healthOf(%s %s) = %s, want %s", tt.state, tt.ready, got.symbol(), tt.want.symbol())
		}
	}
}
