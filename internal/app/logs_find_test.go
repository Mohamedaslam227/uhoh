package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// findRegex types an expression on the log page.
func findRegex(m Model, query string) Model {
	m = pressDesk(m, "/")
	m = send(m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	for _, letter := range query {
		m = pressDesk(m, string(letter))
	}
	return m
}

func TestFindWithRegex(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 130, 24)
	s.write(0, 100, `level=info msg="order %d done"`)
	s.Line(time.Now(), `level=error msg="Timeout after 30s"`)
	s.Line(time.Now(), `level=info msg="connection refused"`)
	s.Line(time.Now(), `level=info msg="a|b"`)
	m = findRegex(tick(m), "timeout|refused")
	want(t, m, "regex /timeout|refused▏ 2 matching lines", "ctrl+r plain text")
	m = pressDesk(m, "enter")
	want(t, m, "match 2 of 2")
	m = pressDesk(m, "tab")
	want(t, m, "| grep -iE -C 10 -- 'timeout|refused'")
	s.Line(time.Now(), `level=error msg="refused again"`)
	m = tick(m)
	want(t, m, "of 3")
	m = pressDesk(m, "e") // together with only errors
	want(t, m, "2 matching lines")
	m = pressDesk(m, "esc", "esc")

	// The same text without regex means just that text.
	m = pressDesk(m, "/")
	m = send(m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	m = pressDesk(m, "a", "|", "b")
	want(t, m, "  /a|b▏ 1 matching line", "ctrl+r use a regex")
}

func TestUnfinishedRegex(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 130, 24)
	s.write(0, 30, "order %d done")
	m = findRegex(tick(m), "order (1|2")
	want(t, m, "! missing closing )", "order 29 done")
	m = pressDesk(tick(m), "enter")
	want(t, m, "does not work yet: missing closing )")
	if !m.logs.typing {
		t.Error("you must be able to finish it")
	}
	want(t, pressDesk(m, ")", "$"), "0 matching lines")
	m = pressDesk(m, "backspace", " ")
	want(t, m, "2 matching lines")
}

func TestNoCountBeforeTheSearchIsDone(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 130, 24)
	s.write(0, 30, "order %d done")
	m = pressDesk(tick(m), "/")
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	want(t, next.(Model), "/o▏ searching…")
	want(t, deliver(next.(Model), cmd), "/o▏ 30 matching lines")
}

func TestPasteARegex(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 130, 24)
	s.write(0, 30, "order %d done")
	m = findRegex(tick(m), "")
	next, cmd := m.Update(tea.PasteMsg{Content: `order \d done` + "\n"})
	want(t, deliver(next.(Model), cmd), `regex /order \d done▏ 10 matching lines`)
}

func TestFinder(t *testing.T) {
	for _, tt := range []struct {
		query, text string
		regex       bool
		want        string // the marked parts
	}{
		{"err", "An ERR, err", false, "ERR,err"},
		{"a.c", "abc a.c", false, "a.c"},
		{"a.c", "abc a.c", true, "abc,a.c"},
		{"", "abc", true, ""},
		{"x*", "axxb", true, "xx"},
		{"^é+", "éé é", true, "éé"},
		{`status=(4|5)\d\d`, "status=200 status=502", true, "status=502"},
	} {
		f, err := newFinder(tt.query, tt.regex)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, place := range f.places(tt.text) {
			got = append(got, tt.text[place[0]:place[1]])
		}
		if strings.Join(got, ",") != tt.want || !f.in(tt.text) {
			t.Errorf("%q in %q: %v", tt.query, tt.text, got)
		}
	}
	f, _ := newFinder("^order", true)
	if !f.inLine("web-1"+podMark+"order 1") || f.inLine("web-1"+podMark+"new order") {
		t.Error("^ means the start of the line, also behind a pod")
	}
	if f, _ = newFinder("web-1", true); !f.inLine("web-1" + podMark + "x") {
		t.Error("you can look for a pod too")
	}
}

func TestRegexOnlyMarksMatchingLines(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 130, 24)
	s.Line(time.Now(), `{"msg":"order paid"}`) // the original line does not start with order
	s.Line(time.Now(), `order sent`)
	m = pressDesk(findRegex(tick(m), "^order"), "enter")
	want(t, m, "match 1 of 1", "order paid")
	marked := m.theme.match.Render("order")
	if got := strings.Count(m.draw(), marked); got != 1 {
		t.Errorf("%d lines are marked, want 1", got)
	}
	m = pressDesk(m, "esc")
	m = pressDesk(m, "/")
	for _, letter := range `"msg":"o` {
		m = pressDesk(m, string(letter))
	}
	want(t, m, `{"msg":"order paid"}`) // a part we would hide shows
}

func TestGrepFlags(t *testing.T) {
	for query, want := range map[string]string{"a|b": "-iE", `\d+`: "-iP", "a.*?b": "-iP", "(?:a)": "-iP"} {
		if got := (&logView{query: query, regex: true}).grepFlags(); got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
	if got := fmt.Sprint((&logView{query: "a|b"}).grepFlags()); got != "-iF" {
		t.Error(got)
	}
}
