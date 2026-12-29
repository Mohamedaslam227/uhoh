// Package tool is what a data tool, such as Postgres or Redis, gives to the
// screen. The screen knows only this package, so a new tool needs no new page.
package tool

import (
	"context"
	"net"
	"time"
)

// DialFunc opens a connection to the server. The tool doesn't know whether that
// is direct or through a tunnel into a pod.
type DialFunc func(ctx context.Context) (net.Conn, error)

// Login is typed by the user and kept in memory only.
type Login struct {
	User, Password, Database string
	Inside                   bool // the connection is made inside the pod, to the server's own socket
}

// LoginError means the server wants a user or a password, or refused this one.
type LoginError struct{ Reason string }

func (e *LoginError) Error() string { return e.Reason }

// Session is one open connection. The screen may call it from many goroutines.
type Session interface {
	Title() string // such as "PostgreSQL 17.2"
	Login() Login  // what worked, with the database that was chosen
	Tabs() []string
	Load(ctx context.Context, r Request) (Page, error)
	Close()
}

// Request says which page to load.
type Request struct {
	Tab       string
	Path      []string // the keys of the rows you opened, one level each
	Find      string   // only if the page has FindOnServer
	Sort      string   // a column name, only if the page has SortOnServer
	Desc      bool
	Offset    int    // skip this many rows, to load more
	Structure bool   // columns and indexes instead of rows
	Query     string // a query the user typed
	Fresh     bool   // the user asked to refresh, so don't use what we remember
}

// Page is what the screen shows, from top to bottom.
type Page struct {
	Gauges   []Gauge
	Problems []string
	Above    []Grid // small tables you only look at
	Grid     Grid   // the table you move in
	Text     string // shown instead of the grid

	Note    string // one line about the page, such as how much is loaded
	Command string // what to type in psql or redis-cli to see the same
	Refresh time.Duration

	More          bool // there are more rows after these
	CanOpen       bool // Enter opens the row's Key. Otherwise it shows the whole row.
	OpensDatabase bool // Enter connects to the database named by Key
	HasStructure  bool
	SortOnServer  bool
	FindOnServer  bool
}

// Gauge is one line with a bar, a number or a small chart.
type Gauge struct {
	Name  string
	Full  float64 // 0 to 1, or less than 0 for no bar
	Words string
	Trend []float64 // oldest first
}

type Grid struct {
	Title   string
	Columns []Column
	Rows    []Row
}

type Column struct {
	Name string
	Kind Kind
}

// Kind says how to show and sort a column. Cells hold plain numbers, such as
// "1048576", and the screen turns them into "1.0 MB".
type Kind int

const (
	Text    Kind = iota
	Number       // shown as it is
	Count        // 18204 becomes 18,204
	Bytes        // 1048576 becomes 1.0 MB
	Seconds      // 90 becomes 1m30s
)

// Null is a cell without a value, which is different from an empty text.
const Null = "\x00"

type Row struct {
	Key     string
	Name    string // for the path on top, if Key is not nice to read
	Cells   []string
	Warning bool
}

const trendLength = 40

// Rate turns a counter that only grows into a speed, and remembers its history.
type Rate struct {
	last  float64
	at    time.Time
	Trend []float64
}

// Add returns the speed since the last call. The first call has no answer yet.
func (r *Rate) Add(total float64, now time.Time) (perSecond float64, ok bool) {
	last, at := r.last, r.at
	seconds := now.Sub(at).Seconds()
	if !at.IsZero() && seconds < 0.5 {
		return r.latest()
	}
	r.last, r.at = total, now
	if at.IsZero() || total < last { // the first call, or the server restarted
		return 0, false
	}
	speed := (total - last) / seconds
	r.Trend = append(r.Trend, speed)
	r.Trend = r.Trend[max(0, len(r.Trend)-trendLength):]
	return speed, true
}

func (r *Rate) latest() (float64, bool) {
	if len(r.Trend) == 0 {
		return 0, false
	}
	return r.Trend[len(r.Trend)-1], true
}
