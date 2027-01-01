package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
)

// shopLog writes 300 lines of three kinds, and one that came last.
func shopLog(s fakeStream) {
	start := time.Now().Add(-time.Minute)
	for i := range 300 {
		line := fmt.Sprintf(`level=info msg="order %d accepted"`, i)
		switch {
		case i%30 == 0:
			line = fmt.Sprintf(`level=error msg="order %d failed: refused"`, i)
		case i%10 == 0:
			line = fmt.Sprintf(`level=warn msg="slow answer: %d ms"`, i)
		}
		s.Line(start.Add(time.Duration(i)*time.Millisecond), line)
	}
	s.Line(time.Now(), `level=info msg="cache is full"`)
}

func TestSimilarLinesAreCounted(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 24)
	shopLog(s)
	m = pressDesk(tick(m), "s")
	want(t, m, "similar lines 4 kinds of lines", "10  ERROR", "order # failed: refused", "20  WARN", "slow answer: # ms",
		"270  INFO", "order # accepted", "cache is full", "Newest of these", `msg="order 270 failed: refused"`)
	all := text(m)
	if strings.Index(all, "# failed") > strings.Index(all, "slow answer") || strings.Index(all, "slow answer") > strings.Index(all, "# accepted") {
		t.Errorf("errors come first, then warnings:\n%s", all)
	}
	if first := pressDesk(m, "t").logs.alike; first.sorted()[0].text != "cache is full" {
		t.Errorf("the newest kind is not first: %v", first.sorted())
	}

	// New lines are added to the counts, and the chosen line stays chosen.
	m = pressDesk(m, "down")
	s.Line(time.Now(), `level=error msg="disk 7 is gone"`)
	s.Line(time.Now(), `level=warn msg="slow answer: 9 ms"`)
	m = tick(m)
	want(t, m, "5 kinds", "21  WARN", "disk # is gone", `msg="slow answer: 9 ms"`)
}

func TestSimilarLinesOpenAndClose(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 24)
	shopLog(s)
	m = pressDesk(tick(m), "s", "enter")
	want(t, m, "only lines like “order # failed: refused” 10 lines", "order 270 failed", "grep -E 'order .* failed.* refused'")
	if strings.Contains(text(m), "accepted") {
		t.Errorf("other lines are still there:\n%s", text(m))
	}
	s.Line(time.Now(), `level=error msg="order 999 failed: refused"`)
	m = tick(m)
	want(t, m, "11 lines", "order 999 failed")
	m = pressDesk(m, "tab")
	want(t, m, "accepted", "lines around each")
	m = pressDesk(m, "tab", "/", "9", "9", "9")
	want(t, m, "1 matching line")
	m = pressDesk(m, "esc") // only the text you looked for
	want(t, m, "11 lines")

	m = pressDesk(m, "esc")
	want(t, m, "similar lines", "11  ERROR")
	m = pressDesk(m, "esc")
	want(t, m, "order 299 accepted", "● live")
	if m.logs.isFiltering() || m.logs.onlyMatches {
		t.Error("a filter is left over")
	}
	if m = pressDesk(m, "esc"); m.logs != nil {
		t.Error("the third esc leaves the logs")
	}
}

func TestOnlyErrorsReplacesSimilarLines(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 24)
	shopLog(s)
	m = pressDesk(tick(m), "s", "enter", "e")
	want(t, m, "only errors and warnings 30 lines", "slow answer")
}

func TestSimilarLinesCountAgainWithOlderLines(t *testing.T) {
	m, c, s := openLogScreen(t, WorkspaceLayout, 120, 24)
	at := time.Now().Add(-time.Hour)
	line := func(s fakeStream, i int) {
		s.Line(at.Add(time.Duration(i)*time.Second), fmt.Sprintf("order %d done", i))
	}
	for i := 400; i < 500; i++ {
		line(s, i)
	}
	m = pressDesk(tick(m), "s")
	want(t, m, "100         ")
	m.logs.opened = time.Now().Add(-time.Minute)
	m = tick(m)
	older := <-c.streams
	for i := range 500 {
		line(older, i)
	}
	m = tick(tick(m))
	if got := m.logs.alike.kinds[logKind{text: "order # done"}].count; got != 500 {
		t.Errorf("counted %d lines, want 500", got)
	}
}

func TestTooManyKindsAreNotHidden(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 120, 24)
	word := strings.NewReplacer("0", "a", "1", "b", "2", "c", "3", "d", "4", "e", "5", "f", "6", "g", "7", "h", "8", "i", "9", "j")
	for i := range mostKinds + 500 {
		s.Line(time.Now(), "hello "+word.Replace(fmt.Sprint(i)))
	}
	m = pressDesk(tick(m), "s")
	want(t, m, "2000 kinds of lines, 500 lines left out: too many kinds")
}

func TestSimilarLinesFitEveryWindow(t *testing.T) {
	for _, size := range [][2]int{{40, 8}, {80, 14}, {100, 24}, {200, 50}} {
		m, _, s := openLogScreen(t, WorkspaceLayout, size[0], size[1])
		for i := range 200 {
			s.Line(time.Now(), strings.Repeat("x", i+1)+" "+strings.Repeat("long ", 80))
		}
		m = pressDesk(tick(m), "s", "end")
		if got := len(m.drawAlike()); got > m.bodyRows() {
			t.Errorf("%v: %d rows, but only %d fit", size, got, m.bodyRows())
		}
		want(t, m, "▌")
	}
}

func TestSimilarLinesOfAllPods(t *testing.T) {
	a := kindOf("web-1" + podMark + "order 1 done")
	if b := kindOf("web-2" + podMark + "order 2 done"); a != b {
		t.Errorf("%v and %v are the same kind", a, b)
	}
	now := time.Now()
	c := kindCount{1, now, now, logstore.Line{Text: "new"}}.plus(kindCount{1, now.Add(-time.Second), now.Add(-time.Second), logstore.Line{Text: "old"}})
	if c.count != 2 || c.example.Text != "new" || !c.first.Before(c.last) {
		t.Errorf("out of order lines: %+v", c)
	}
}
