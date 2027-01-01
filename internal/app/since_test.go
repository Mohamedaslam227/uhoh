package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

func TestLastChangeBeforeAProblem(t *testing.T) {
	now := time.Now()
	version := func(set, owner, what, details string, ago time.Duration) kubernetes.Row {
		return kubernetes.Row{Namespace: "shop", Name: owner, Created: now.Add(-ago), Labels: map[string]string{kubernetes.VersionLabel: set},
			Cells: []string{"", what, owner, details}}
	}
	m := send(New(t.Context(), deskCluster{}, Options{}), tea.WindowSizeMsg{Width: 140, Height: 40})
	m.desk.versions = versionsIn([]kubernetes.Row{ // the newest first, as the cluster gives them
		version("web-2", "web", "new version", "web:1 → web:2", 10*time.Hour),
		{Namespace: "shop", Name: "helm/web", Cells: []string{"", "helm revision 2", "helm/web", "deployed"}},
		version("old-2", "old", "new version", "old:1 → old:2", 90*time.Hour),
		version("new-1", "new", kubernetes.FirstVersion, "new:1", 100*time.Hour),
		version("web-1", "web", kubernetes.FirstVersion, "web:1", 200*time.Hour),
	})
	failing := func(set string, sinceAgo time.Duration) kubernetes.Pod {
		p := pod("shop", "a", "ImagePullBackOff")
		p.Version = set
		if sinceAgo > 0 {
			p.NotReadySince = now.Add(-sinceAgo)
		}
		return p
	}
	for name, tt := range map[string]struct {
		pod        kubernetes.Pod
		short, far string
	}{
		"soon after":             {failing("web-2", 10*time.Hour-4*time.Minute), "started 4m after: web:1 → web:2", "10h ago: web:1 → web:2. This pod is not ready since 4m after that."},
		"much later":             {failing("web-2", time.Hour), "", "10h ago: web:1 → web:2. This pod is not ready since 9h after that."},
		"start not known":        {failing("web-2", 0), "last change 10h ago: web:1 → web:2", "10h ago: web:1 → web:2"},
		"not known, and old":     {failing("old-2", 0), "", "3d ago: old:1 → old:2"},
		"first version":          {failing("new-1", 100*time.Hour-time.Minute), "started 1m after: its first version", "4d ago: its first version. This pod is not ready since 1m after that."},
		"back to an old one":     {failing("web-1", time.Minute), "", ""},
		"made by something else": {failing("", time.Minute), "", ""},
	} {
		if got := m.sinceWords(tt.pod); got != tt.short {
			t.Errorf("%s: got %q, want %q", name, got, tt.short)
		}
		if got := m.changeFact(tt.pod); got != tt.far {
			t.Errorf("%s: got %q, want %q", name, got, tt.far)
		}
	}

	m = send(m, podsLoaded{pods: []kubernetes.Pod{failing("web-2", 10*time.Hour-4*time.Minute)}, at: now})
	want(t, m, "can't download its image   started 4m after: web:1 → web:2")
	want(t, pressDesk(m, "enter"), "Last change     10h ago: web:1 → web:2. This pod is not ready since 4m after that.")
	for _, line := range strings.Split(text(send(m, tea.WindowSizeMsg{Width: 90, Height: 30})), "\n") {
		if n := len([]rune(line)); n > 90 {
			t.Errorf("a line is %d wide: %s", n, line)
		}
	}
}

func TestUsefulPart(t *testing.T) {
	const words = "started 4m after: web:1 → web:2"
	for room, want := range map[int]string{60: words, 31: words, 30: words, 29: "", 14: "", -5: ""} {
		if got := usefulPart(words, room); got != want {
			t.Errorf("room %d: got %q, want %q", room, got, want)
		}
	}
	long := "started 4m after: " + strings.Repeat("x", 50)
	if got := usefulPart(long, 40); got != long {
		t.Errorf("got %q, but the start of the change fits", got)
	}
}
