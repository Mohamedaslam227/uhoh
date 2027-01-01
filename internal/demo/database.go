package demo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// OpenTool opens a made-up server. All tools show the same few pages here.
func OpenTool(_ context.Context, kind string, _ tool.DialFunc, login tool.Login) (tool.Session, error) {
	if login.Database == "" {
		login.Database = "shop"
	}
	return &session{kind: kind, login: login, started: time.Now()}, nil
}

type session struct {
	kind    string
	login   tool.Login
	started time.Time
}

func (s *session) Title() string     { return "demo " + s.kind }
func (s *session) Login() tool.Login { return s.login }
func (s *session) Tabs() []string {
	if s.kind == "postgres" {
		return []string{"Overview", "Tables", "Unused indexes"}
	}
	return []string{"Overview", "Tables"}
}
func (s *session) Close() {}

var tables = []struct {
	name       string
	rows, size int
}{{"orders", 184203, 96 << 20}, {"customers", 20418, 12 << 20}, {"products", 312, 1 << 20}, {"payments", 180977, 71 << 20}}

const (
	rowsAtOnce = 100
	mostRows   = 500 // the demo pretends that no table has more
)

func (s *session) Load(_ context.Context, r tool.Request) (tool.Page, error) {
	switch {
	case r.Query != "":
		return tool.Page{}, errors.New("this is the demo, so queries don't work")
	case len(r.Path) > 0:
		return rowsOf(r), nil
	case r.Tab == "Unused indexes":
		return unusedIndexes, nil
	case r.Tab == "Tables":
		p := tool.Page{CanOpen: true, Grid: tool.Grid{Columns: []tool.Column{{Name: "TABLE"}, {Name: "ROWS", Kind: tool.Count}, {Name: "SIZE", Kind: tool.Bytes}}}}
		for _, t := range tables {
			p.Grid.Rows = append(p.Grid.Rows, tool.Row{Key: t.name, Cells: []string{t.name, fmt.Sprint(t.rows), fmt.Sprint(t.size)}})
		}
		return p, nil
	}
	var trend []float64
	seconds := time.Since(s.started).Seconds()
	for i := range 40 {
		trend = append(trend, 60+25*math.Sin((seconds+float64(i)*2)/9))
	}
	return tool.Page{
		Refresh: 2 * time.Second,
		Gauges: []tool.Gauge{
			{Name: "Connections", Full: 0.34, Words: "34 of 100"},
			{Name: "Cache hits", Full: -1, Words: "98%"},
			{Name: "Work", Full: -1, Words: fmt.Sprintf("%.0f per second", trend[len(trend)-1]), Trend: trend},
		},
		Problems: []string{"table payments was never cleaned up"},
	}, nil
}

func rowsOf(r tool.Request) tool.Page {
	p := tool.Page{
		Command: "select * from " + r.Path[0],
		More:    r.Offset+rowsAtOnce < mostRows,
		Grid:    tool.Grid{Columns: []tool.Column{{Name: "id", Kind: tool.Number}, {Name: "name"}, {Name: "note"}, {Name: "created"}}},
	}
	for i := r.Offset; i < min(r.Offset+rowsAtOnce, mostRows); i++ {
		note := tool.Null
		if i%3 == 0 {
			note = "gift"
		}
		p.Grid.Rows = append(p.Grid.Rows, tool.Row{Cells: []string{fmt.Sprint(i + 1), fmt.Sprintf("%s %d", strings.TrimSuffix(r.Path[0], "s"), i+1), note, "2026-01-15 09:30:00"}})
	}
	return p
}

var unusedIndexes = tool.Page{
	Command: "select * from pg_stat_user_indexes where idx_scan = 0;",
	Note:    "62 MB in 3 indexes, not used since 2026-03-02",
	Grid: tool.Grid{
		Columns: []tool.Column{{Name: "INDEX"}, {Name: "TABLE"}, {Name: "SIZE", Kind: tool.Bytes}, {Name: "WRITES TO TABLE", Kind: tool.Count}, {Name: "NOTE"}, {Name: "DEFINITION"}},
		Rows: []tool.Row{
			{Cells: []string{"payments_note_idx", "public.payments", fmt.Sprint(41 << 20), "180977", "", "CREATE INDEX payments_note_idx ON public.payments USING btree (note)"}},
			{Cells: []string{"orders_created_idx", "public.orders", fmt.Sprint(19 << 20), "552609", "", "CREATE INDEX orders_created_idx ON public.orders USING btree (created)"}},
			{Cells: []string{"customers_city_idx", "public.customers", fmt.Sprint(2 << 20), "21002", "building it failed, or is not done", "CREATE INDEX customers_city_idx ON public.customers USING btree (city)"}},
		},
	},
}
