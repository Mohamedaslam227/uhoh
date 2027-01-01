package app

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

const (
	// A problem that starts longer after a change probably has another reason.
	soonAfter = time.Hour
	// If we don't know when a problem started, an older change is no news.
	recentChange = 24 * time.Hour
)

// versions are the versions of all Deployments that the cluster still knows.
type versions struct {
	byName map[string]kubernetes.Row // by "namespace/replicaset"
	newest map[string]string         // the newest ReplicaSet, by "namespace/deployment"
}

// versionsIn reads them from the list of changes, which has the newest first.
func versionsIn(changes []kubernetes.Row) versions {
	v := versions{map[string]kubernetes.Row{}, map[string]string{}}
	for _, r := range changes {
		set := r.Labels[kubernetes.VersionLabel]
		if set == "" || len(r.Cells) < 4 {
			continue
		}
		v.byName[r.Namespace+"/"+set] = r
		if owner := r.Namespace + "/" + r.Name; v.newest[owner] == "" {
			v.newest[owner] = set
		}
	}
	return v
}

// lastChange is the change before the trouble of this pod. It says only what happened
// after what, never that one is the cause. Started is how long after the change the
// trouble began, or less than 0 if we can't tell.
func (m Model) lastChange(p kubernetes.Pod) (change kubernetes.Row, started time.Duration, ok bool) {
	v := m.desk.versions
	change, ok = v.byName[p.Namespace+"/"+p.Version]
	if !ok || p.Version == "" || v.newest[p.Namespace+"/"+change.Name] != p.Version {
		// An old version can be back since any moment. The cluster doesn't keep when.
		return kubernetes.Row{}, 0, false
	}
	started = -1
	if !p.NotReadySince.IsZero() && !p.NotReadySince.Before(change.Created) {
		started = p.NotReadySince.Sub(change.Created)
	}
	return change, started, true
}

// whatChanged is such as "shop:1 → shop:2".
func whatChanged(change kubernetes.Row) string {
	if change.Cells[1] == kubernetes.FirstVersion {
		return "its first version"
	}
	return change.Cells[3]
}

// sinceWords stands behind a problem on the overview, or is "" if it is no news.
func (m Model) sinceWords(p kubernetes.Pod) string {
	change, started, ok := m.lastChange(p)
	now := time.Now()
	switch {
	case !ok:
		return ""
	case started >= 0 && started <= soonAfter:
		return "started " + kubernetes.Age(change.Created, change.Created.Add(started)) + " after: " + whatChanged(change)
	case started < 0 && now.Sub(change.Created) <= recentChange:
		return "last change " + kubernetes.Age(change.Created, now) + " ago: " + whatChanged(change)
	}
	return ""
}

// changeFact is the same for the page of the pod, where there is room for more.
func (m Model) changeFact(p kubernetes.Pod) string {
	change, started, ok := m.lastChange(p)
	if !ok {
		return ""
	}
	words := kubernetes.Age(change.Created, time.Now()) + " ago: " + whatChanged(change)
	if h := healthOf(p); started >= 0 && h <= warning {
		words += ". This pod is not ready since " + kubernetes.Age(change.Created, change.Created.Add(started)) + " after that."
	}
	return words
}

// usefulPart cuts a text like "started 4m after: shop:1 → shop:2" to the room there is,
// or leaves it out if not enough of the change would be left to understand it.
func usefulPart(words string, room int) string {
	head, _, _ := strings.Cut(words, ": ")
	if ansi.StringWidth(words) > room && ansi.StringWidth(head)+14 > room {
		return ""
	}
	return words
}
