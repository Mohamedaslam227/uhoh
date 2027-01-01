package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// opensData says if Enter goes into the database instead of the pod. A pod with a
// problem opens as a pod, because then you want to know why.
func opensData(p kubernetes.Pod) bool {
	return p.Kind != classify.App && healthOf(p) == healthy && !isFinished(p)
}

// handleKey decides what each key does.
func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.notice = ""
	m.laterSeq++ // you moved on, so nothing may still pop up
	switch {
	case msg.String() == "ctrl+c":
		return m, tea.Quit
	case m.picker.open:
		return m, m.handlePickerKey(msg)
	case m.logs != nil:
		return m, m.handleLogKey(msg)
	case m.paper != nil:
		return m, m.handlePaperKey(msg)
	case m.change != nil:
		return m, m.handleChangeKey(msg)
	case m.data != nil:
		return m, m.handleDataKey(msg)
	case m.finding && m.typeInFind(msg):
		return m, nil
	}
	if cmd, ok := m.handleSharedKey(msg.String()); ok {
		return m, cmd
	}
	return m.layoutNow().key(m, msg.String())
}

// handleSharedKey handles the keys that work the same in every layout.
func (m *Model) handleSharedKey(key string) (tea.Cmd, bool) {
	switch key {
	case "t":
		return m.switchLayout(), true
	case "T":
		m.pickColours()
	case ":":
		m.pickAnything()
	case "c":
		m.pickCluster()
	case "a":
		m.pickAction()
	default:
		return nil, false
	}
	return nil, true
}

// typeInFind handles keys while the find text is open. It returns false for keys
// that keep their normal meaning, such as the arrows and Enter.
func (m *Model) typeInFind(msg tea.KeyPressMsg) bool {
	switch {
	case msg.String() == "esc":
		m.stopFinding()
		return true
	case msg.String() == "backspace":
		if letters := []rune(m.query); len(letters) > 0 {
			m.query = string(letters[:len(letters)-1])
		}
	case msg.Text != "":
		m.query += msg.Text
	default:
		return false
	}
	m.refresh()
	m.moveTo(0) // the first match
	return true
}

func (m *Model) stopFinding() {
	m.finding, m.query = false, ""
	m.refresh()
}
