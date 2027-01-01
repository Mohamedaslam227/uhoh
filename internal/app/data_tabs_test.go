package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestTabBarAlwaysShowsTheOpenTab(t *testing.T) {
	m := deskScreen(t, Options{}, 100, 30)
	names := []string{"Overview", "Tables", "Databases", "Slow queries", "Connections", "Unused indexes", "Replicas"}
	for _, width := range []int{30, 40, 70, 200} {
		for open, name := range names {
			bar := ansi.Strip(m.tabBar(names, open, width))
			if !strings.Contains(bar, " "+name+" ") || ansi.StringWidth(bar) > width {
				t.Errorf("width %d: %q does not show %s", width, bar, name)
			}
			if all := strings.Contains(bar, names[0]) && strings.Contains(bar, names[len(names)-1]); all == strings.ContainsAny(bar, "‹›") {
				t.Errorf("width %d: wrong arrows in %q", width, bar)
			}
		}
	}
}
