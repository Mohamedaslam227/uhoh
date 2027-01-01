package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// sidebarGroup is a heading with the places under it. The overview has no group.
type sidebarGroup struct {
	title       string
	first, size int // its places are next to each other
}

func (g sidebarGroup) has(place int) bool { return place >= g.first && place < g.first+g.size }

func sidebarGroups() []sidebarGroup {
	var groups []sidebarGroup
	place := overviewPlace
	add := func(title string) {
		place++
		if len(groups) == 0 || groups[len(groups)-1].title != title {
			groups = append(groups, sidebarGroup{title: title, first: place})
		}
		groups[len(groups)-1].size++
	}
	for _, r := range kubernetes.Resources {
		add(r.Group)
	}
	for _, v := range podViews() {
		add(v.group)
	}
	return groups
}

// openGroups says which groups fit in the height. The one with the cursor is always
// open. The others follow from the top, and stay folded if there is no room.
func openGroups(groups []sidebarGroup, cursor, height int) []bool {
	open := make([]bool, len(groups))
	room := height - 1 - len(groups) // the overview and the headings are always there
	mine := max(0, slices.IndexFunc(groups, func(g sidebarGroup) bool { return g.has(cursor) }))
	open[mine] = true
	room -= groups[mine].size
	for i, g := range groups {
		if !open[i] && g.size <= room {
			open[i] = true
			room -= g.size
		}
	}
	return open
}

// sidebar fits in the height of the screen, and never hides something without saying so.
func (m Model) sidebar() []string {
	t, d, height := m.theme, m.desk, m.bodyRows()
	type line struct {
		text   string
		places int // how many you miss if this line is not on screen
	}
	var lines []line
	names, cursorLine := places(), 0
	entry := func(place int) {
		if place == d.sidebarCursor {
			cursorLine = len(lines)
		}
		indent := "  " // under its heading
		if place == overviewPlace {
			indent = ""
		}
		style := t.text
		if place == d.place {
			style = t.key
		}
		lines = append(lines, line{m.row(sidebarWidth, d.onSidebar && place == d.sidebarCursor, []cell{{style, indent + names[place]}}), 1})
	}

	groups := sidebarGroups()
	open := openGroups(groups, d.sidebarCursor, height)
	airy := len(names)+2*len(groups) <= height // room for an empty line above each heading
	entry(overviewPlace)
	for i, g := range groups {
		title := strings.ToUpper(g.title)
		if !open[i] {
			count := fmt.Sprint(" ", g.size)
			lines = append(lines, line{t.muted.Render(ruled("▸ "+title, sidebarWidth-ansi.StringWidth(count)) + count), g.size})
			continue
		}
		if airy {
			lines = append(lines, line{})
		}
		lines = append(lines, line{t.muted.Render(ruled("  "+title, sidebarWidth)), 0})
		for place := g.first; place < g.first+g.size; place++ {
			entry(place)
		}
	}

	// On a very short screen even that is too much, so scroll with the cursor.
	top := max(0, min(cursorLine-height/2, len(lines)-height))
	end := min(len(lines), top+height)
	shown := make([]string, 0, height)
	for _, l := range lines[top:end] {
		shown = append(shown, l.text)
	}
	missing := func(hidden []line) string {
		total := 0
		for _, l := range hidden {
			total += l.places
		}
		return fmt.Sprintf("%d more", total)
	}
	if height >= 3 { // or else the cursor would have no line left
		if top > 0 {
			shown[0] = "  " + t.muted.Render("↑ "+missing(lines[:top+1]))
		}
		if end < len(lines) {
			shown[len(shown)-1] = "  " + t.muted.Render("↓ "+missing(lines[end-1:]))
		}
	}
	return shown
}

// ruled puts a line behind a heading, so you see where a new part starts.
func ruled(heading string, width int) string {
	rest := width - ansi.StringWidth(heading) - 1
	if rest < 1 {
		return fit(heading, width)
	}
	return heading + " " + strings.Repeat("─", rest)
}

// groupAfter is the first place of the next group, or the last place of all.
func groupAfter(place int) int {
	for _, g := range sidebarGroups() {
		if g.first > place {
			return g.first
		}
	}
	return len(places()) - 1
}

// groupBefore is the start of this group, or of the one before if you are there already.
func groupBefore(place int) int {
	before := overviewPlace
	for _, g := range sidebarGroups() {
		if g.first < place {
			before = g.first
		}
	}
	return before
}
