package app

import (
	"slices"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// podView is a page in the sidebar that shows the live pods in its own way. Finding,
// opening, logs, actions and the box to go to anything work by themselves.
type podView struct {
	group    string // the heading in the sidebar. Keep pages of one group together
	title    string
	columns  []string
	rows     func(m Model) []deskRow // one row for each pod, with a cell for each column
	command  string                  // the kubectl command that comes closest
	empty    string                  // what to say without rows, or "" for "No … here"
	podTable bool                    // it starts with podColumns, so s can sort it and Enter opens databases
}

// podViews lists them all, in the order of the sidebar. Add yours here.
func podViews() []podView {
	return []podView{
		{group: "Data", title: "Databases", columns: append(slices.Clone(podColumns), "PORT"), rows: Model.databaseRows, command: "kubectl get pods", podTable: true},
		{group: "Advice", title: "Right-sizing", columns: sizingColumns, rows: Model.sizingRows, command: "kubectl top pods"},
		{group: "Advice", title: "Check-up", columns: checkupColumns, rows: Model.checkupRows, command: "kubectl get pods", empty: "No risky settings found"},
		{group: "Advice", title: "Security", columns: securityColumns, rows: Model.securityRows, command: "kubectl get pods", empty: "No dangerous settings found"},
	}
}

// view is the pod view that is open, if there is one.
func (d desk) view() (podView, bool) {
	i := d.place - len(kubernetes.Resources) - 1
	if i < 0 {
		return podView{}, false
	}
	return podViews()[i], true
}

// databaseRows are only the pods that hold a database, with its port.
func (m Model) databaseRows() []deskRow {
	pods := slices.DeleteFunc(m.podsShown(), func(p kubernetes.Pod) bool { return p.Kind == classify.App })
	rows := m.podTable(pods)
	for i, p := range pods {
		rows[i].row.Cells = append(rows[i].row.Cells, p.Port)
	}
	return rows
}
