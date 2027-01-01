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
		return []string{"Overview", "Tables", "Unused indexes", "Replicas"}
	}
	return []string{"Overview", "Tables", "Biggest keys", "Never expire"}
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
	case (r.Tab == "Biggest keys" || r.Tab == "Never expire") && len(r.Path) > 0:
		return tool.Page{Text: "the demo has no values", Note: "string, 5 bytes", Command: "GET " + r.Path[0]}, nil
	case r.Tab == "Biggest keys":
		return biggestKeys, nil
	case r.Tab == "Never expire":
		return neverExpire, nil
	case len(r.Path) > 0:
		return rowsOf(r), nil
	case r.Tab == "Unused indexes":
		return unusedIndexes, nil
	case r.Tab == "Replicas":
		return replicas, nil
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

var replicas = tool.Page{
	Refresh: 2 * time.Second,
	Command: "select * from pg_stat_replication;",
	Note:    "2 replicas, the one furthest behind is first. No time means it has caught up",
	Above: []tool.Grid{{
		Title:   "SLOTS, WHICH KEEP FILES ON DISK UNTIL THEY ARE READ",
		Columns: []tool.Column{{Name: "SLOT"}, {Name: "TYPE"}, {Name: "IN USE"}, {Name: "KEEPS", Kind: tool.Bytes}},
		Rows: []tool.Row{
			{Cells: []string{"old_report", "logical", "no", fmt.Sprint(3 << 30)}, Warning: true},
			{Cells: []string{"copy_1", "physical", "yes", fmt.Sprint(16 << 20)}},
		},
	}},
	Grid: tool.Grid{
		Title: "REPLICAS OF THIS SERVER",
		Columns: []tool.Column{{Name: "NAME"}, {Name: "FROM"}, {Name: "STATE"}, {Name: "COMMIT WAITS FOR IT"},
			{Name: "NOT SENT", Kind: tool.Bytes}, {Name: "BEHIND", Kind: tool.Bytes}, {Name: "BEHIND FOR", Kind: tool.Seconds}},
		Rows: []tool.Row{
			{Cells: []string{"copy-2", "192.0.2.12", "streaming", "no", fmt.Sprint(40 << 20), fmt.Sprint(310 << 20), "184"}, Warning: true},
			{Cells: []string{"copy-1", "192.0.2.11", "streaming", "yes", "0", "0", tool.Null}},
		},
	},
}

var biggestKeys = tool.Page{
	CanOpen: true, Command: "MEMORY USAGE search:index", Note: "18204 keys, 212.4 MB, the biggest 200 are shown, r measures again",
	Grid: tool.Grid{
		Columns: []tool.Column{{Name: "KEY"}, {Name: "TYPE"}, {Name: "MEMORY", Kind: tool.Bytes}, {Name: "% OF ALL", Kind: tool.Number}, {Name: "EXPIRES IN", Kind: tool.Seconds}},
		Rows: []tool.Row{
			{Key: "search:index", Cells: []string{"search:index", "hash", fmt.Sprint(96 << 20), "45.2", tool.Null}},
			{Key: "session:archive", Cells: []string{"session:archive", "zset", fmt.Sprint(41 << 20), "19.3", tool.Null}},
			{Key: "cart:1042", Cells: []string{"cart:1042", "string", fmt.Sprint(3 << 20), "1.4", "5400"}},
		},
	},
}

var neverExpire = tool.Page{
	CanOpen: true, Command: "MEMORY USAGE search:index", Note: "34% of all keys never expire: 6190 keys, 141.0 MB, the biggest 200 are shown, r measures again",
	Above: []tool.Grid{{
		Title:   "WHERE THEY ARE",
		Columns: []tool.Column{{Name: "FOLDER"}, {Name: "KEYS", Kind: tool.Count}, {Name: "MEMORY", Kind: tool.Bytes}},
		Rows:    []tool.Row{{Cells: []string{"search:", "1", fmt.Sprint(96 << 20)}}, {Cells: []string{"session:", "6189", fmt.Sprint(45 << 20)}}},
	}},
	Grid: tool.Grid{
		Title:   "BIGGEST KEYS WITHOUT AN EXPIRY",
		Columns: []tool.Column{{Name: "KEY"}, {Name: "TYPE"}, {Name: "MEMORY", Kind: tool.Bytes}, {Name: "% OF THESE", Kind: tool.Number}},
		Rows: []tool.Row{
			{Key: "search:index", Cells: []string{"search:index", "hash", fmt.Sprint(96 << 20), "68.1"}},
			{Key: "session:archive", Cells: []string{"session:archive", "zset", fmt.Sprint(41 << 20), "29.1"}},
			{Key: "session:7", Cells: []string{"session:7", "string", fmt.Sprint(900 << 10), "0.6"}},
		},
	},
}
