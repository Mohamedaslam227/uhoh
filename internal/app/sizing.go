package app

import (
	"cmp"
	"slices"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

var sizingColumns = []string{"NAME", "CPU", "ASKS", "LIMIT", "MEMORY", "ASKS", "LIMIT", "ADVICE"}

// sizingRows compares what pods use with what they ask for, worst first.
func (m Model) sizingRows() []deskRow {
	d := m.desk
	type item struct {
		row   deskRow
		waste int64
	}
	var items []item
	for _, n := range m.namespaces {
		if d.namespace != "" && d.namespace != n.name {
			continue
		}
		for _, p := range m.pods[n.name] {
			use, known := d.usage.Pods[p.Namespace+"/"+p.Name]
			if !known || isFinished(p) {
				continue
			}
			row := m.podRow(p)
			words, h, waste := advice(use, p.Requests, p.Limits)
			amount := func(n int64, text func(int64) string) string {
				if n == 0 {
					return "-"
				}
				return text(n)
			}
			row.health = h
			row.row.Cells = []string{p.Name,
				cpuText(use.CPU), amount(p.Requests.CPU, cpuText), amount(p.Limits.CPU, cpuText),
				memoryText(use.Memory), amount(p.Requests.Memory, memoryText), amount(p.Limits.Memory, memoryText), words}
			items = append(items, item{row, waste})
		}
	}
	slices.SortStableFunc(items, func(a, b item) int {
		return cmp.Or(cmp.Compare(a.row.health, b.row.health), cmp.Compare(b.waste, a.waste))
	})
	rows := make([]deskRow, len(items))
	for i := range items {
		rows[i] = items[i].row
	}
	return rows
}

// advice looks only at this moment. A pod can need much more at other times.
func advice(use, asks, limit kubernetes.Amount) (words string, h health, waste int64) {
	const mebi = 1 << 20
	idleCPU, idleMemory := asks.CPU-use.CPU, asks.Memory-use.Memory
	waste = max(0, idleCPU) + max(0, idleMemory/(4*mebi)) // a core is worth about 4 GB
	switch {
	case limit.Memory > 0 && use.Memory*10 >= limit.Memory*9:
		return "near memory limit", warning, 1 << 40 // may be killed, so this comes first
	case limit.CPU > 0 && use.CPU*10 >= limit.CPU*9:
		return "at CPU limit, slowed", warning, 1 << 39
	case asks.Memory > 0 && use.Memory > 2*asks.Memory:
		return "asks too little memory", warning, waste
	case asks.CPU == 0 && asks.Memory == 0:
		return "asks for nothing", healthy, 0
	case idleCPU >= 200 && asks.CPU > 4*use.CPU, idleMemory >= 512*mebi && asks.Memory > 4*use.Memory:
		return "asks too much for now", healthy, waste
	}
	return "", healthy, waste
}
