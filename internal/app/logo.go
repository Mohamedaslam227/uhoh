package app

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// The name in big letters, two rows high.
var logo = [2]string{
	"▄ ▄ █▄▄ ▄▄▄ █▄▄",
	"█▄█ █ █ █▄█ █ █",
}

const logoWidth = sidebarWidth + 1 // as wide as the sidebar, so it stands on top of it

// hasLogo is false on a narrow screen, where the words matter more.
func (m Model) hasLogo() bool { return m.width >= sidebarMinWidth }

// withLogo puts the logo in front of the first two lines. They are drawn on a
// narrower screen to make room. The logo has the colour of the cluster's health.
func (m Model) withLogo(draw func(m Model, logo bool) [2]string) []string {
	if !m.hasLogo() {
		lines := draw(m, false)
		return lines[:]
	}
	style := m.theme.health[healthy]
	switch {
	case m.err != nil || m.total.health() != healthy:
		style = m.theme.health[broken]
	case m.loadedAt.IsZero():
		style = m.theme.key
	}
	narrow := m
	narrow.width -= logoWidth
	lines := draw(narrow, true)
	for i := range lines {
		lines[i] = "  " + bold(style).Render(logo[i]) + strings.Repeat(" ", logoWidth-2-lipgloss.Width(logo[i])) + lines[i]
	}
	return lines[:]
}

func bold(s lipgloss.Style) lipgloss.Style { return s.Bold(true) }
