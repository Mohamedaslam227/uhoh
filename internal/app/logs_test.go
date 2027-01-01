package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// logCluster gives the test the other end of each log stream.
type logCluster struct {
	deskCluster
	streams chan fakeStream
}

type fakeStream struct {
	kubernetes.LogOutput
	name string
	ctx  context.Context
	kubernetes.LogQuery
}

func (logCluster) Containers(context.Context, string, string) ([]string, error) {
	return []string{"app", "proxy"}, nil
}

func (c logCluster) StreamLogs(ctx context.Context, q kubernetes.LogQuery, out kubernetes.LogOutput) {
	c.streams <- fakeStream{out, q.Namespace + "/" + q.Pod + "/" + q.Container, ctx, q}
	<-ctx.Done()
}

// openLogScreen opens the logs of the first pod with a problem.
func openLogScreen(t *testing.T, layout string, width, height int) (Model, logCluster, fakeStream) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := logCluster{streams: make(chan fakeStream, 5)}
	m := send(New(t.Context(), c, Options{Layout: layout}), tea.WindowSizeMsg{Width: width, Height: height})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	if layout == MapLayout {
		m = pressDesk(m, "enter")
	}
	m = pressDesk(m, "l")
	if m.logs == nil {
		t.Fatal("l did not open the logs")
	}
	return m, c, <-c.streams
}

func (s fakeStream) write(from, n int, text string) {
	for i := from; i < from+n; i++ {
		s.Line(time.Now(), fmt.Sprintf(text, i))
	}
}

// tick lets the screen see the new lines and finish its search.
func tick(m Model) Model {
	next, cmd := m.Update(logTick{m.logs.seq})
	return deliver(next.(Model), cmd)
}

func TestLogsOpenInBothThemes(t *testing.T) {
	for _, layout := range []string{WorkspaceLayout, MapLayout} {
		m, _, s := openLogScreen(t, layout, 120, 20)
		if s.name != "shop/worker/app" {
			t.Errorf("%s: opened %s", layout, s.name)
		}
		want(t, m, "Reading the last lines", "worker › app (1 of 2)", "kubectl logs -f worker -n shop -c app --tail=100")
		s.write(0, 100, "line %d end")
		m = tick(m)
		want(t, m, "line 99 end", "● live", "100 lines")

		m = pressDesk(m, "esc")
		if m.logs != nil {
			t.Errorf("%s: esc did not close the logs", layout)
		}
		if s.ctx.Err() == nil {
			t.Errorf("%s: the stream still runs after esc", layout)
		}
	}
}

func TestLogsHoldStillWhileYouRead(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 20)
	s.write(0, 100, "line %d end")
	m = pressDesk(tick(m), "up", "up")
	want(t, m, "line 97 end", "paused · 0 new lines")
	s.write(100, 50, "line %d end")
	m = tick(m)
	want(t, m, "line 97 end", "paused · 50 new lines")
	if strings.Contains(text(m), "line 98 end") {
		t.Error("the view moved while paused")
	}
	want(t, pressDesk(m, "home"), "line 0 end")
	want(t, pressDesk(m, "end"), "line 149 end", "● live")
}

func TestLogsFindEverythingSaved(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 20)
	s.write(0, 100, "line %d end")
	s.Line(time.Now(), "Payment FAILED one")
	s.write(101, 100, "line %d end")
	s.Line(time.Now(), "payment failed two")
	s.write(202, 100, "line %d end")
	m = pressDesk(tick(m), "/", "f", "a", "i", "l")
	want(t, m, "2 matching lines", "line 301 end") // typing does not move the view

	m = pressDesk(m, "enter")
	want(t, m, "match 2 of 2", "failed two", "line 200 end", "line 202 end", "paused") // with the lines around it
	m = pressDesk(m, "n")
	want(t, m, "match 1 of 2", "FAILED one")
	m = pressDesk(m, "n")
	want(t, m, "no older match", "FAILED one")
	m = pressDesk(m, "N")
	want(t, m, "match 2 of 2")

	s.Line(time.Now(), "it failed again")
	m = pressDesk(tick(m), "N")
	want(t, m, "match 3 of 3", "it failed again")

	m = pressDesk(m, "esc") // the first esc only clears the find
	if m.logs == nil || m.logs.query != "" {
		t.Error("esc must clear the find first")
	}
}

func TestLogsMoveSidewaysToAMatch(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 80, 20)
	s.Line(time.Now(), strings.Repeat("é", 300)+" needle")
	m = pressDesk(tick(m), "/", "n", "e", "e", "d", "enter")
	want(t, m, "needle")
}

func TestLogsNextContainer(t *testing.T) {
	m, c, first := openLogScreen(t, WorkspaceLayout, 120, 20)
	first.write(0, 5, "old %d")
	m = pressDesk(tick(m), "x")
	second := <-c.streams
	if second.name != "shop/worker/proxy" || first.ctx.Err() == nil {
		t.Errorf("opened %s, first stream stopped: %v", second.name, first.ctx.Err() != nil)
	}
	second.write(0, 5, "fresh %d")
	m = tick(m)
	want(t, m, "fresh 4", "proxy (2 of 2)")
	if strings.Contains(text(m), "old") {
		t.Error("shows lines of the other container")
	}
}

func TestLogsShowProblems(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 20)
	s.write(0, 3, "line %d")
	s.Status("the container stopped", true)
	want(t, tick(m), "the container stopped", "no stream", "line 2")
}

func TestLogScreenAlwaysFits(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 20)
	s.write(0, 100, "error 你好 %d "+strings.Repeat("wide ", 100))
	m = pressDesk(tick(m), "/", "w", "i", "d", "e")
	for _, size := range [][2]int{{4, 1}, {5, 3}, {12, 6}, {40, 10}, {200, 60}} {
		m = send(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(m.draw(), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for _, line := range lines {
			if w := ansi.StringWidth(line); w != size[0] {
				t.Errorf("%v: a line is %d wide", size, w)
				break
			}
		}
	}
}

func TestLogsOnlyMatches(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 140, 20) // 15 rows
	for i := range 1000 {
		word := "fine"
		if i%100 == 50 {
			word = "it's bad"
		}
		s.Line(time.Now(), fmt.Sprintf("line %d %s", i, word))
	}
	m = pressDesk(tick(m), "/", "'", "s", " ", "b", "enter", "tab")
	want(t, m, "match 10 of 10", "line 950 it's bad", "line 943 fine", "10 lines around", `grep -iF -C 10 -- ''\''s b'`)
	m = pressDesk(m, "n")
	want(t, m, "match 9 of 10", "line 850 it's bad")

	// Walk up to the start, then down to the end. Every row must appear.
	for _, key := range []string{"up", "down"} {
		m = pressDesk(m, "end")
		if key == "down" {
			m = pressDesk(m, "home")
		}
		seen := map[int]bool{}
		for range 260 {
			for _, line := range m.logRows() {
				seen[line] = true
			}
			if len(m.logRows()) != 15 {
				t.Fatalf("%s: %d rows", key, len(m.logRows()))
			}
			m = pressDesk(m, key)
		}
		if len(seen) != 10*21+1 { // 10 groups, and the gap
			t.Errorf("%s: saw %d different rows, want 211", key, len(seen))
		}
	}

	m = pressDesk(m, "end")
	s.write(1000, 5, "line %d it's bad")
	want(t, tick(m), "line 1004 it's bad", "live") // new matches arrive
	want(t, pressDesk(m, "tab"), "line 999 fine")  // all lines again
	if m = pressDesk(m, "esc"); m.logs.onlyMatches {
		t.Error("esc must also show all lines again")
	}
}

// Older lines arrive on a second stream. What you read must stay where it is.
func TestLogsLoadOlderLines(t *testing.T) {
	m, c, small := openLogScreen(t, WorkspaceLayout, 140, 20)
	start := time.Now()
	line := func(s fakeStream, from, to int) {
		for i := from; i < to; i++ {
			s.Line(start.Add(time.Duration(i)*time.Millisecond), fmt.Sprintf("line %d end", i))
		}
	}
	line(small, 4900, 5000)
	m = tick(m)
	want(t, m, "line 4999 end")
	m.logs.opened = time.Now().Add(-time.Minute)
	m = tick(m)
	big := <-c.streams
	if small.Tail != 100 || big.Tail != 2000 {
		t.Fatalf("asked for %d and then %d lines", small.Tail, big.Tail)
	}
	m = pressDesk(m, "home", "/", "4", "9", "1", "0", "enter")
	want(t, m, "loading older", "match 1 of 1", "line 4910 end")
	before := text(m)[strings.Index(text(m), "line 49"):]

	line(big, 3000, 4990) // not caught up yet
	m = tick(m)
	if m.logs.next != 100 || small.ctx.Err() != nil {
		t.Fatal("swapped too early")
	}
	line(small, 5000, 5010)
	line(big, 4990, 5010)
	m = tick(tick(tick(m)))
	if small.ctx.Err() == nil || m.logs.next != 2010 {
		t.Fatalf("not swapped: %d lines", m.logs.next)
	}
	if after := text(m)[strings.Index(text(m), "line 49"):]; strings.Split(after, "\n")[3] != strings.Split(before, "\n")[3] {
		t.Errorf("the view moved:\n%s\nbefore:\n%s", after, before)
	}
	want(t, m, "match 1 of 1", "home loads older ones", "10 new lines")

	m = pressDesk(m, "esc", "home") // asks for the next part
	want(t, m, "line 3000 end")
	if next := <-c.streams; next.Tail != 20_000 {
		t.Errorf("asked for %d lines", next.Tail)
	} else {
		line(next, 3000, 5010) // there is nothing older
	}
	m = tick(m)
	want(t, m, "that is all Kubernetes has")
	if m = pressDesk(m, "esc"); m.logs != nil || big.ctx.Err() == nil {
		t.Error("esc did not close everything")
	}
}

func TestLogsAreReadable(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 100, 20)
	s.Line(time.Now(), `{"level":"info","ts":"2026-01-01T00:00:00Z","msg":"order paid","id":7}`)
	s.Line(time.Now(), `{"level":"error","msg":"card refused","why":"`+strings.Repeat("long ", 40)+`THE_END"}`)
	s.Line(time.Now(), "just text")
	m = tick(m)
	want(t, m, "INFO  order paid  id=7", "ERROR card refused", "just text", "1 error")
	if strings.Contains(text(m), "THE_END") || strings.Contains(text(m), `"msg"`) {
		t.Error("one row each, and no JSON")
	}
	want(t, pressDesk(m, "w"), "THE_END") // the whole line
	want(t, pressDesk(m, "w", "v"), `{"level":"info","ts"`)
	m = pressDesk(m, "v")
	want(t, pressDesk(m, "/", "2", "0", "2", "6", "-", "0", "1"), `"ts":"2026-01-01`) // a hidden part shows when you look for it

	m = pressDesk(m, "esc", "e")
	want(t, m, "only errors and warnings", "1 line", "card refused")
	if strings.Contains(text(m), "just text") {
		t.Error("e must hide the other lines")
	}
	want(t, pressDesk(m, "tab"), "just text", "lines around each")
	want(t, pressDesk(m, "esc"), "just text", "order paid")
}

func TestLogsWrappedAlwaysShowTheNewest(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 100, 20)
	for i := range 50 {
		s.Line(time.Now(), fmt.Sprintf("start %d %s stop %d", i, strings.Repeat("word ", 50), i))
	}
	m = pressDesk(tick(m), "w")
	want(t, m, "stop 49", "live")
	m = pressDesk(m, "up")
	want(t, m, "paused")
	for range 60 {
		m = pressDesk(m, "down")
	}
	want(t, m, "stop 49", "live") // going down to the end follows again
}

func TestLogsBeforeTheLastRestart(t *testing.T) {
	m, c, now := openLogScreen(t, WorkspaceLayout, 160, 20)
	m = pressDesk(m, "p")
	before := <-c.streams
	if !before.Previous || now.ctx.Err() == nil {
		t.Errorf("asked for %+v", before.LogQuery)
	}
	before.Line(time.Now(), "out of memory")
	want(t, tick(m), "out of memory", "before the last restart", "kubectl logs --previous worker")
	pressDesk(m, "p")
	if again := <-c.streams; again.Previous {
		t.Error("p must go back to the live log")
	}
}

// The logs of all pods of an app are one log, in the order of time.
func TestLogsOfAnApp(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := logCluster{streams: make(chan fakeStream, 5)}
	m := send(New(t.Context(), c, Options{}), tea.WindowSizeMsg{Width: 140, Height: 20})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	m = deliver(m, m.openAppLogs(kubernetes.Deployments, "shop", "web"))
	one, two := <-c.streams, <-c.streams
	if one.Pod > two.Pod {
		one, two = two, one
	}
	if one.name != "shop/web-1-a/app" || two.name != "shop/web-1-b/app" {
		t.Fatalf("opened %s and %s", one.name, two.name)
	}
	start := time.Now()
	two.Line(start.Add(2*time.Second), "second")
	one.Line(start.Add(1*time.Second), "first")
	one.Line(start.Add(3*time.Second), "ERROR third")
	for range 40 {
		if m = tick(m); m.logs.next == 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	want(t, m, "all pods of this deployment", "1-a", "1-b", "--all-pods")
	screen := text(m)
	if a, b, c := strings.Index(screen, "first"), strings.Index(screen, "second"), strings.Index(screen, "third"); a < 0 || a > b || b > c {
		t.Errorf("wrong order:\n%s", screen)
	}
	if m = pressDesk(m, "esc"); one.ctx.Err() == nil || two.ctx.Err() == nil {
		t.Error("esc did not stop the streams")
	}
}

func (logCluster) PodsOf(context.Context, kubernetes.Resource, string, string) ([]kubernetes.Pod, error) {
	return []kubernetes.Pod{{Namespace: "shop", Name: "web-1-a", Containers: "app"}, {Namespace: "shop", Name: "web-1-b", Containers: "app proxy"}}, nil
}

// A pod that writes nothing must not look like a page that stands still.
func TestLogsSayWhenThePodIsSilent(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 20)
	s.Line(time.Now().Add(-26*time.Hour), "the last words")
	m = tick(m)
	want(t, m, "the last words", "nothing written for "+kubernetes.Age(time.Now().Add(-26*time.Hour), time.Now()), "live")
	s.Line(time.Now(), "back again")
	if m = tick(m); strings.Contains(text(m), "nothing written") {
		t.Errorf("it writes again:\n%s", text(m))
	}
	s.Status("lost the connection", true)
	if m = tick(m); strings.Contains(text(m), "● live") {
		t.Errorf("not live without a connection:\n%s", text(m))
	}
}

// One pod with a problem does not stop an app, but losing the cluster does.
func TestLogsOfAnAppAreLost(t *testing.T) {
	var feed logFeed
	feed.setStatus("a", "waiting to start", true)
	if feed.isLost(true) || !feed.isLost(false) {
		t.Error("the other pods still write")
	}
	feed.setStatus("", "no answer", true)
	if !feed.isLost(true) {
		t.Error("no pod can write")
	}
}
