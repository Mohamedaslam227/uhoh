package demo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/app"
	"github.com/Mohamedaslam227/uhoh/internal/logline"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

var _ app.Source = (*Cluster)(nil)

// Every cell needs a column, or the screen would show it in the wrong place.
func TestTablesAreComplete(t *testing.T) {
	c := New(time.Now())
	for _, r := range kubernetes.Resources {
		table, err := c.List(t.Context(), r, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range table.Rows {
			if len(row.Cells) != len(table.Columns) {
				t.Errorf("%s: %q has %d cells for %d columns", r.Name, row.Name, len(row.Cells), len(table.Columns))
			}
		}
	}
}

func TestToolsExist(t *testing.T) {
	for _, w := range workloads {
		if _, ok := tools.Named(w.kind); w.kind != "" && !ok {
			t.Errorf("%s has the unknown kind %q", w.name, w.kind)
		}
	}
}

// Asking for more must give the same lines again, and uhoh must understand them.
func TestLogs(t *testing.T) {
	c := New(time.Now())
	read := func(name string, tail, want int) []string {
		var lines []string
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c.StreamLogs(ctx, kubernetes.LogQuery{Namespace: "shop", Pod: name, Tail: tail}, kubernetes.LogOutput{
			Status: func(string, bool) {},
			Line: func(_ time.Time, text string) {
				if lines = append(lines, text); len(lines) == want {
					cancel()
				}
			},
		})
		return lines
	}
	few, many := read("checkout", 50, 50), read("checkout", 200, 200)
	if few[0] != many[150] {
		t.Errorf("the lines differ:\n%s\n%s", few[0], many[150])
	}
	problems := 0
	for _, line := range many {
		if logline.Parse(line).Level >= logline.Error {
			problems++
		}
	}
	if problems == 0 {
		t.Error("no errors found in\n" + strings.Join(many[:3], "\n"))
	}
}

func TestNothingChanges(t *testing.T) {
	c := New(time.Now())
	if err := c.Apply(t.Context(), kubernetes.Change{}, kubernetes.Preview{}); err == nil {
		t.Error("Apply must say that it did nothing")
	}
}
