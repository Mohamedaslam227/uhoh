package app

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// The names of the layouts.
const (
	WorkspaceLayout = "workspace"
	MapLayout       = "map"
)

// layout is one way to arrange the screen. All layouts show the same data. Logs,
// databases, changes and the box to choose something cover the whole screen, so a
// layout doesn't need to draw those.
type layout struct {
	name string

	draw    func(m Model) string                           // the whole screen, m.height lines of m.width
	key     func(m Model, key string) (tea.Model, tea.Cmd) // what a key does
	keys    func(m Model, problem [2]string) [][2]string   // the keys at the bottom. problem is for "next problem".
	command func(m Model) string                           // the kubectl command that shows the same
	moveTo  func(m *Model, row int)                        // puts the cursor on a row
	chosen  func(m Model) (target, bool)                   // what the cursor is on, for actions and logs
	tables  bool                                           // it needs tables and CPU and memory, which cost work
}

// layouts lists them all. Add yours here. The first is the standard one, and t goes
// to the next. It is a function, because layouts and their keys need each other.
func layouts() []layout {
	return []layout{
		{
			name: WorkspaceLayout, tables: true,
			draw: Model.drawDesk, key: Model.handleDeskKey, keys: Model.deskKeys, command: Model.deskCommand,
			moveTo: func(m *Model, row int) { m.desk.list.moveTo(row, len(m.desk.rows), m.deskListRows()) },
			chosen: Model.chosenOnDesk,
		},
		{
			name: MapLayout,
			draw: Model.drawMapLayout, key: Model.mapKey, keys: Model.mapKeys, command: Model.mapCommand,
			moveTo: (*Model).moveOnMap, chosen: Model.chosenOnMap,
		},
	}
}

// layoutNamed finds a layout, or else the standard one.
func layoutNamed(name string) layout {
	all := layouts()
	return all[max(0, slices.IndexFunc(all, func(l layout) bool { return l.name == name }))]
}

func (m Model) layoutNow() layout { return layoutNamed(m.layout) }

func (m *Model) moveTo(row int) { m.layoutNow().moveTo(m, row) }

func (m Model) chosen() (target, bool) { return m.layoutNow().chosen(m) }

// switchLayout goes to the next layout.
func (m *Model) switchLayout() tea.Cmd {
	all := layouts()
	at := slices.IndexFunc(all, func(l layout) bool { return l.name == m.layout })
	m.layout = all[(at+1)%len(all)].name
	m.help = false
	m.stopFinding()
	return tea.Batch(m.openPlace(m.desk.place), m.restartUsage(), m.save())
}

// pickColours shows every theme. Choosing one changes the screen at once.
func (m *Model) pickColours() {
	var all []choice
	for _, t := range m.opts.Themes {
		all = append(all, choice{"colours", t.Name, func(m *Model) tea.Cmd {
			m.useTheme(t.Name)
			return m.save()
		}})
	}
	m.openPicker("Choose colours", all)
}

// save remembers the layout and the colours for next time.
func (m Model) save() tea.Cmd {
	layout, colours, quiet, save := m.layout, m.colours, m.quiet, m.opts.Save
	return func() tea.Msg {
		if save == nil {
			return nil
		}
		if err := save(layout, colours, quiet); err != nil {
			return notice("could not remember your choice: " + err.Error())
		}
		return nil
	}
}
