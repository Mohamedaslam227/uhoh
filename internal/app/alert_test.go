package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestOnlyNewTroubleRings(t *testing.T) {
	var a alerts
	now := time.Now()
	owned := func(name, owner, state string) kubernetes.Pod {
		p := pod("shop", name, state)
		p.Owner = owner
		return p
	}
	check := func(after time.Duration, want string, pods ...kubernetes.Pod) {
		t.Helper()
		now = now.Add(after)
		var names []string
		for _, p := range a.newTrouble(pods, now) {
			names = append(names, p.Name)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("rings for %q, want %q", got, want)
		}
	}
	old, web := owned("old-1", "", "CrashLoopBackOff"), owned("web-1", "Deployment/web", "Running")
	check(0, "", old, web)
	check(time.Second, "", old, web)
	web.State = "CrashLoopBackOff"
	check(time.Second, "web-1", old, web)
	check(time.Second, "", old, web, owned("web-2", "Deployment/web", "Error")) // the same app
	web.State = "Running"
	check(time.Minute, "", old, web)
	web.State = "Error"
	check(time.Minute, "", old, web) // it crashes again and again
	web.State = "Running"
	check(time.Minute, "", old, web)
	check(calmFor, "", old, web)
	web.State = "Error"
	check(time.Minute, "web-1", old, web) // it was fine for a while
	check(time.Second, "", old, web, owned("slow-1", "", "Pending"))
	check(time.Second, "a-1 b-1", old, web, owned("b-1", "", "Error"), owned("a-1", "", "ImagePullBackOff"))
}

func TestAlertRings(t *testing.T) {
	quiet := false
	m := deskScreen(t, Options{Save: func(_, _ string, q bool) error { quiet = q; return nil }}, 120, 30)
	ring := func(name string) string {
		t.Helper()
		pods := append(shop(), pod("shop", name+"\x1b]0;x", "Error"))
		next, cmd := m.Update(podsLoaded{pods: pods, at: time.Now()})
		m = next.(Model)
		if cmd == nil {
			return ""
		}
		raw, _ := cmd().(tea.RawMsg)
		return fmt.Sprint(raw.Msg)
	}
	ring("first") // the start, when everything is old
	m.notice = ""
	m.alerts.started = true
	got := ring("second")
	if !strings.HasPrefix(got, "\a\x1b]9;uhoh: shop/second") || strings.Count(got, "\x1b") != 1 || strings.Count(got, "\a") != 2 {
		t.Errorf("sends %q", got)
	}
	want(t, m, "new problem: shop/second")

	m = pressDesk(typeText(pressDesk(m, ":"), "alerts"), "enter")
	want(t, m, "done: alerts are off")
	if got := ring("third"); got != "" || !quiet {
		t.Errorf("it is off, but sends %q (saved: %v)", got, quiet)
	}
	m = pressDesk(typeText(pressDesk(m, ":"), "alerts"), "enter")
	want(t, m, "done: alerts are on")
}
