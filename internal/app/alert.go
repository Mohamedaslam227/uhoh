package app

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// calmFor is how long an app must be fine before it can ring again. A pod that keeps
// crashing runs for a moment each time, and that is still the same problem.
const calmFor = 10 * time.Minute

// alerts remembers what was wrong, so only something new rings.
type alerts struct {
	started bool
	lastBad map[string]time.Time // by app: "namespace/Deployment/web"
}

// newTrouble returns one pod of every app that started to fail. What was already
// broken when you opened uhoh is on the screen, and is no news.
func (a *alerts) newTrouble(pods []kubernetes.Pod, now time.Time) []kubernetes.Pod {
	if a.lastBad == nil {
		a.lastBad = map[string]time.Time{}
	}
	var found []kubernetes.Pod
	bad := map[string]bool{}
	for _, p := range pods {
		app := p.Namespace + "/" + cmp.Or(p.Owner, p.Name)
		if healthOf(p) != broken || bad[app] {
			continue
		}
		bad[app] = true
		if last, known := a.lastBad[app]; a.started && (!known || now.Sub(last) > calmFor) {
			found = append(found, p)
		}
	}
	for app, last := range a.lastBad {
		if now.Sub(last) > calmFor {
			delete(a.lastBad, app)
		}
	}
	for app := range bad {
		a.lastBad[app] = now
	}
	a.started = true
	slices.SortFunc(found, func(x, y kubernetes.Pod) int {
		return cmp.Or(cmp.Compare(x.Namespace, y.Namespace), cmp.Compare(x.Name, y.Name))
	})
	return found
}

// alert rings when something new fails. The terminal decides how that looks: a
// sound, a flash, or a mark on the tab. Some also show the message on the desktop.
func (m *Model) alert(pods []kubernetes.Pod, now time.Time) tea.Cmd {
	found := m.alerts.newTrouble(pods, now)
	if len(found) == 0 || m.quiet {
		return nil
	}
	p := found[0]
	words := oneLine(p.Namespace + "/" + p.Name + " " + describe(p))
	if more := len(found) - 1; more > 0 {
		words += fmt.Sprintf(", and %d more", more)
	}
	if m.notice == "" {
		m.notice = "new problem: " + words
	}
	return tea.Raw("\a\x1b]9;uhoh: " + words + "\a")
}

func (m Model) alertChoice() choice {
	name := "Turn alerts off: no sound when something starts to fail"
	if m.quiet {
		name = "Turn alerts on: a sound when something starts to fail"
	}
	return choice{"action", name, func(m *Model) tea.Cmd {
		m.quiet = !m.quiet
		m.notice = "done: alerts are on"
		if m.quiet {
			m.notice = "done: alerts are off"
		}
		return m.save()
	}}
}
