package app

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// checkEvery is the pause between two looks while waiting.
const checkEvery = 5 * time.Second

// CheckOptions are for "uhoh check", which has no screen.
type CheckOptions struct {
	Cluster, Namespace string
	Wait               time.Duration // how long everything may take to become healthy
}

// CheckResult is what one look found.
type CheckResult struct {
	Problems  []string // one line each
	Starting  []string // not done yet, which is no problem by itself
	Unchecked []string // what we could not look at, and why
	Pods      int
}

// Check looks for everything that is broken, the same way the screen does. With a
// wait, it looks again until all is well or the time is over, and progress gets a line
// when something changes.
func Check(ctx context.Context, source Source, o CheckOptions, progress io.Writer) CheckResult {
	deadline := time.Now().Add(o.Wait)
	said := ""
	for {
		r := checkOnce(ctx, source, o.Namespace)
		left := time.Until(deadline)
		if r.done() || left <= 0 || ctx.Err() != nil {
			return r
		}
		if words := fmt.Sprintf("waiting: %s, %d still starting", plural(len(r.Problems), "problem"), len(r.Starting)); words != said {
			said = words
			fmt.Fprintln(progress, words)
		}
		select {
		case <-time.After(min(checkEvery, left)):
		case <-ctx.Done():
		}
	}
}

func (r CheckResult) done() bool {
	return len(r.Problems)+len(r.Starting)+len(r.Unchecked) == 0
}

func checkOnce(ctx context.Context, source Source, namespace string) CheckResult {
	ctx, cancel := context.WithTimeout(ctx, 2*loadTimeout)
	defer cancel()
	var r CheckResult
	pods, err := source.ListPods(ctx, namespace)
	if err != nil {
		r.Unchecked = append(r.Unchecked, "Pods: "+oneLine(err.Error()))
	} else if len(pods) == 0 {
		r.Unchecked = append(r.Unchecked, "Pods: there are none. Is the namespace right?") // all well would be a guess
	}
	r.Pods = len(pods)
	slices.SortFunc(pods, func(a, b kubernetes.Pod) int {
		return cmp.Or(cmp.Compare(healthOf(a), healthOf(b)), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	for _, p := range pods {
		words := fmt.Sprintf("pod %s/%s  %s", p.Namespace, p.Name, describe(p))
		switch h := healthOf(p); {
		case h <= warning:
			r.Problems = append(r.Problems, oneLine(words))
		case h == changing:
			r.Starting = append(r.Starting, oneLine(words))
		}
	}

	kinds := []kubernetes.Resource{kubernetes.Services, kubernetes.CronJobs}
	for _, r := range kubernetes.Resources {
		if r.CanRestart() { // everything that can have a stuck rollout
			kinds = append(kinds, r)
		}
	}
	if namespace == "" { // an account for one namespace may not see the nodes
		kinds = append(kinds, kubernetes.Nodes)
	}
	for _, kind := range kinds {
		table, err := source.List(ctx, kind, namespace)
		if err != nil {
			r.Unchecked = append(r.Unchecked, kind.Title+": "+oneLine(err.Error()))
			continue
		}
		if isUnknown(table) {
			r.Unchecked = append(r.Unchecked, kind.Title+": the cluster did not tell everything")
		}
		for _, row := range table.Rows {
			h := rowHealth(table.Columns, row)
			if h != broken && (h != changing || !kind.CanRestart()) {
				continue
			}
			name := row.Name
			if row.Namespace != "" {
				name = row.Namespace + "/" + name
			}
			words := oneLine(strings.TrimSpace(kind.Singular + " " + name + "  " + reasonOf(table.Columns, row)))
			if h == broken {
				r.Problems = append(r.Problems, words)
			} else {
				r.Starting = append(r.Starting, words)
			}
		}
	}
	return r
}

// isUnknown says if we put a ? in a column, because the cluster refused a question.
func isUnknown(t kubernetes.Table) bool {
	for i, c := range t.Columns {
		if !slices.Contains([]string{kubernetes.RolloutColumn, kubernetes.LastRunColumn, kubernetes.PodsReadyColumn, kubernetes.PressureColumn}, c.Name) {
			continue
		}
		if slices.ContainsFunc(t.Rows, func(r kubernetes.Row) bool { return i < len(r.Cells) && r.Cells[i] == "?" }) {
			return true
		}
	}
	return false
}

// reasonOf is the cell that says why a row is not healthy.
func reasonOf(columns []kubernetes.Column, row kubernetes.Row) string {
	for _, name := range []string{"Problem", kubernetes.RolloutColumn, kubernetes.LastRunColumn, kubernetes.PodsReadyColumn, kubernetes.PressureColumn, "Status"} {
		i := slices.IndexFunc(columns, func(c kubernetes.Column) bool { return strings.EqualFold(c.Name, name) })
		if i < 0 || i >= len(row.Cells) {
			continue
		}
		switch value := row.Cells[i]; {
		case value == "", value == "-", value == "?":
		case name == kubernetes.PressureColumn && value == "none": // then it is the status
		case name == kubernetes.PodsReadyColumn:
			return value + " pods ready, so nobody answers"
		case name == kubernetes.PressureColumn:
			return "low on " + strings.TrimPrefix(value, "low on ")
		default:
			return value
		}
	}
	return ""
}

// Exit codes of "uhoh check".
const (
	CheckPassed  = 0
	CheckFailed  = 1
	CheckUnknown = 2 // we could not look at everything, so we can't say that all is well
)

// Report writes the result, and returns the exit code.
func (r CheckResult) Report(out io.Writer, o CheckOptions) int {
	for _, line := range r.Problems {
		fmt.Fprintln(out, "✗", line)
	}
	for _, line := range r.Starting {
		fmt.Fprintln(out, "◌", line)
	}
	for _, line := range r.Unchecked {
		fmt.Fprintln(out, "? could not check", line)
	}
	if !r.done() {
		fmt.Fprintln(out)
	}
	where := shortName(o.Cluster)
	if o.Namespace != "" {
		where += ", namespace " + o.Namespace
	}
	switch {
	case len(r.Problems) > 0:
		fmt.Fprintf(out, "FAILED: %s in %s\n", plural(len(r.Problems), "problem"), where)
		return CheckFailed
	case len(r.Unchecked) > 0:
		fmt.Fprintf(out, "UNKNOWN: some of %s could not be checked\n", where)
		return CheckUnknown
	case len(r.Starting) > 0 && o.Wait > 0:
		fmt.Fprintf(out, "FAILED: %d not ready after %s in %s\n", len(r.Starting), o.Wait, where)
		return CheckFailed
	}
	starting := ""
	if n := len(r.Starting); n > 0 {
		starting = fmt.Sprintf(", %d still starting (use -wait to wait for them)", n)
	}
	fmt.Fprintf(out, "OK: nothing is broken in %s, %s%s\n", where, plural(r.Pods, "pod"), starting)
	return CheckPassed
}
