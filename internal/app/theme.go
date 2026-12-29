package app

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/Mohamedaslam227/uhoh/internal/theme"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// styles are the colours of a theme, ready to use. Red, yellow and green are only
// used for health.
type styles struct {
	badge, badgeBad, badgeGood lipgloss.Style
	text, strong, muted, key   lipgloss.Style
	match                      lipgloss.Style // what you searched for

	names    []lipgloss.Style // to tell things apart
	selected color.Color      // background of the highlighted row
	health   map[health]lipgloss.Style
	kind     map[string]lipgloss.Style // of each tool
}

func newStyles(p theme.Palette) styles {
	fg := func(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }
	badge := func(c string) lipgloss.Style { return fg(p.OnBadge).Background(lipgloss.Color(c)).Bold(true) }
	s := styles{
		badge: badge(p.Accent), badgeBad: badge(p.Bad), badgeGood: badge(p.Good), match: badge(p.Warning),
		text: lipgloss.NewStyle(), strong: lipgloss.NewStyle().Bold(true), muted: fg(p.Muted), key: fg(p.Accent).Bold(true),
		selected: lipgloss.Color(p.Selected),
		health:   map[health]lipgloss.Style{broken: fg(p.Bad), warning: fg(p.Warning), changing: fg(p.Changing), healthy: fg(p.Good)},
		kind:     map[string]lipgloss.Style{},
	}
	for _, c := range p.Names {
		s.names = append(s.names, fg(c))
	}
	for i, t := range tools.All { // a new tool gets a colour without touching the themes
		s.kind[t.Name] = s.names[i%len(s.names)]
	}
	return s
}

// useTheme changes the colours, for the terminal's own background.
func (m *Model) useTheme(name string) {
	t := theme.Named(m.opts.Themes, name)
	if len(t.Dark.Names) == 0 { // no themes were given, which happens in tests
		all, _ := theme.All("")
		t = theme.Named(all, name)
	}
	p := t.Light
	if m.dark {
		p = t.Dark
	}
	m.colours, m.theme = t.Name, newStyles(p)
}
