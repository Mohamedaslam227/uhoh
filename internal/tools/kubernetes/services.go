package kubernetes

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PodsReadyColumn is what stands behind a Service, such as "2/3".
const PodsReadyColumn = "Pods ready"

// NoPods is in that column if a Service finds no pods at all.
const NoPods = "no pods"

// Behind counts the pods, or other addresses, that a Service sends traffic to.
type Behind struct{ Ready, Total int }

func (c *Cluster) services(ctx context.Context, namespace string) (Table, error) {
	var (
		wait   sync.WaitGroup
		table  Table
		behind map[string]Behind
		err    error
	)
	wait.Go(func() { table, err = c.list(ctx, Services, namespace, "") })
	// If this account may not read them, the rest of the table is still useful.
	wait.Go(func() { behind, _ = c.behindServices(ctx, namespace) })
	wait.Wait()
	if err != nil {
		return Table{}, err
	}
	return WithPodsReady(table, behind), nil
}

// behindServices reads what the cluster itself uses to send traffic, by
// "namespace/service".
func (c *Cluster) behindServices(ctx context.Context, namespace string) (map[string]Behind, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	ready := map[string]map[string]bool{} // for each Service, its addresses
	opts := metav1.ListOptions{Limit: pageSize}
	for {
		list, err := c.client.DiscoveryV1().EndpointSlices(namespace).List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("list endpoint slices: %w", err)
		}
		for _, slice := range list.Items {
			name := slice.Labels[discoveryv1.LabelServiceName]
			if name == "" {
				continue
			}
			key := slice.Namespace + "/" + name
			if ready[key] == nil {
				ready[key] = map[string]bool{}
			}
			for _, e := range slice.Endpoints {
				if e.Conditions.Terminating != nil && *e.Conditions.Terminating {
					continue
				}
				// A pod can be in several slices, such as one for IPv4 and one for IPv6.
				id := strings.Join(e.Addresses, ",")
				if e.TargetRef != nil {
					id = e.TargetRef.Kind + "/" + e.TargetRef.Name
				}
				ready[key][id] = ready[key][id] || answers(e.Conditions)
			}
		}
		if opts.Continue = list.Continue; opts.Continue == "" {
			break
		}
	}

	behind := make(map[string]Behind, len(ready))
	for key, addresses := range ready {
		b := Behind{Total: len(addresses)}
		for _, ok := range addresses {
			if ok {
				b.Ready++
			}
		}
		behind[key] = b
	}
	return behind, nil
}

// answers prefers "serving". "Ready" is always true for a Service that also wants
// pods that are not ready. Kubernetes says that an unknown value means yes.
func answers(c discoveryv1.EndpointConditions) bool {
	if c.Serving != nil {
		return *c.Serving
	}
	return c.Ready == nil || *c.Ready
}

// WithPodsReady adds the column, and puts Services with a problem on top, the worst first. Behind
// is nil if we could not read it.
func WithPodsReady(t Table, behind map[string]Behind) Table {
	kind := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == "Type" })
	selector := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == "Selector" })
	cell := func(row Row, at int) string {
		if at < 0 || at >= len(row.Cells) {
			return ""
		}
		return row.Cells[at]
	}
	words := func(row Row) string {
		b, known := behind[row.Namespace+"/"+row.Name]
		chooses := cell(row, selector) != "" && cell(row, selector) != "<none>"
		switch {
		case cell(row, kind) == "ExternalName":
			return "-" // only another name for something outside
		case behind == nil:
			return "?"
		case b.Total > 0:
			return fmt.Sprintf("%d/%d", b.Ready, b.Total)
		case known || chooses:
			return NoPods
		}
		return "-"
	}

	return withColumn(t, 1, PodsReadyColumn, words, func(value string) int {
		switch ready, total, isPair := strings.Cut(value, "/"); {
		case isPair && ready == "0":
			return 0
		case value == NoPods:
			return 1
		case isPair && ready != total:
			return 2
		}
		return 3
	})
}

// withColumn adds a column, and sorts the rows by how urgent its value is.
func withColumn(t Table, at int, name string, value func(Row) string, urgency func(string) int) Table {
	if len(t.Columns) < at {
		return t
	}
	type item struct {
		row     Row
		urgency int
	}
	var items []item
	for _, row := range t.Rows {
		v := value(row)
		if len(row.Cells) >= at {
			row.Cells = slices.Insert(slices.Clone(row.Cells), at, v)
		}
		items = append(items, item{row, urgency(v)})
	}
	slices.SortStableFunc(items, func(a, b item) int { return a.urgency - b.urgency })

	added := Table{Columns: slices.Insert(slices.Clone(t.Columns), at, Column{Name: name})}
	for _, i := range items {
		added.Rows = append(added.Rows, i.row)
	}
	return added
}

// withProblem adds what is wrong in full. That is too long for the list, so you see it
// in the details.
func withProblem(t Table, problem func(Row) string) Table {
	last := len(t.Columns)
	added := Table{Columns: append(slices.Clone(t.Columns), Column{Name: "Problem", Wide: true})}
	for _, row := range t.Rows {
		if len(row.Cells) == last {
			row.Cells = append(slices.Clone(row.Cells), problem(row))
		}
		added.Rows = append(added.Rows, row)
	}
	return added
}
