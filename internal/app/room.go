package app

import (
	"fmt"
	"slices"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// roomColumns say how full a node is. "Free" is what is not promised to a pod yet. That
// decides if a new pod fits, also if the other pods use much less than they asked for.
// CPU and memory are what is used, as in the list of pods.
var roomColumns = []string{"CPU", "Memory", "CPU free", "Mem free", "Pods"}

// withRoom adds them to the table of nodes, from the live pods.
func (m Model) withRoom(t kubernetes.Table) kubernetes.Table {
	type room struct {
		promised kubernetes.Amount
		pods     int64
	}
	// Started with -n, we see only some of the pods, so we can't know.
	knowPods := m.opts.Namespace == "" && !m.loadedAt.IsZero()
	taken := map[string]room{}
	for _, pods := range m.pods {
		for _, p := range pods {
			if p.Done {
				continue
			}
			r := taken[p.Node]
			r.promised.CPU += p.Promised.CPU
			r.promised.Memory += p.Promised.Memory
			r.pods++
			taken[p.Node] = r
		}
	}

	at := 1 + slices.IndexFunc(t.Columns, func(c kubernetes.Column) bool { return c.Name == kubernetes.PressureColumn })
	if at == 0 {
		return t
	}
	full := kubernetes.Table{}
	var columns []kubernetes.Column
	for _, name := range roomColumns {
		columns = append(columns, kubernetes.Column{Name: name})
	}
	full.Columns = append(slices.Insert(slices.Clone(t.Columns), at, columns...), kubernetes.Column{Name: "Room", Wide: true})
	for _, row := range t.Rows {
		cells, whole := []string{"?", "?", "?", "?", "?"}, "" // whole is for the details
		i := slices.IndexFunc(m.desk.nodes, func(n kubernetes.NodeUsage) bool { return n.Name == row.Name })
		if i >= 0 {
			n, r := m.desk.nodes[i], taken[row.Name]
			if knowPods {
				cells[2] = cores(max(0, n.Capacity.CPU-r.promised.CPU))
				cells[3] = memoryText(max(0, n.Capacity.Memory-r.promised.Memory))
				cells[4] = fmt.Sprint(r.pods)
				whole = fmt.Sprintf("%s of %s cores and %s of %s memory are not promised to a pod yet. It has %d of at most %d pods.",
					cells[2], cores(n.Capacity.CPU), cells[3], memoryText(n.Capacity.Memory), r.pods, n.MaxPods)
			}
			if n.Used.Memory > 0 { // a node always uses some, so 0 means no metrics
				cells[0] = percentText(n.Used.CPU, n.Capacity.CPU)
				cells[1] = percentText(n.Used.Memory, n.Capacity.Memory)
			}
		}
		if len(row.Cells) == len(t.Columns) {
			row.Cells = append(slices.Insert(slices.Clone(row.Cells), at, cells...), whole)
		}
		full.Rows = append(full.Rows, row)
	}
	return full
}

func percentText(part, whole int64) string {
	if whole <= 0 {
		return "?"
	}
	return fmt.Sprintf("%d%%", part*100/whole)
}
