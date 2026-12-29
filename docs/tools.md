# Add a tool

A tool is a kind of server that `uhoh` can open, such as Postgres. It returns pages with
gauges and tables, and `uhoh` draws them. So you write no code for the screen.

## 1. Describe it

Make a folder, such as `internal/tools/mysql`, with a `tool.go`:

```go
package mysql

import (
	"regexp"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

var Tool = tool.Tool{
	Name:   "mysql",
	Image:  regexp.MustCompile(`(^|-)(mysql|mariadb)$`), // the end of the image name
	Port:   3306,
	Login:  [3]string{"User", "Password", "Database"},
	Open:   open,
	Shell:  "mysql",
	Prompt: "mysql> ",
}
```

The other fields help to find the port and to connect without a password. They are explained in
[definition.go](../internal/tool/definition.go).

## 2. Connect and make pages

`open` returns a [`tool.Session`](../internal/tool/tool.go):

```go
func open(ctx context.Context, dial tool.DialFunc, login tool.Login) (tool.Session, error) {
	conn, err := dial(ctx) // already goes through the cluster
	if err != nil {
		return nil, err
	}
	// Log in on conn here. If the server wants a password, return &tool.LoginError{Reason: "…"},
	// and uhoh asks for it.
	return &session{conn: conn, login: login}, nil
}

type session struct {
	conn  net.Conn
	login tool.Login
}

func (s *session) Title() string     { return "MySQL 9" }
func (s *session) Login() tool.Login { return s.login }
func (s *session) Tabs() []string    { return []string{"Overview", "Tables"} }
func (s *session) Close()            { s.conn.Close() }

func (s *session) Load(ctx context.Context, r tool.Request) (tool.Page, error) {
	if len(r.Path) > 0 { // you opened a row: r.Path has its Key
		return tool.Page{Text: "The rows of " + r.Path[0]}, nil
	}
	return tool.Page{
		CanOpen: true,
		Grid: tool.Grid{
			Columns: []tool.Column{{Name: "TABLE"}, {Name: "SIZE", Kind: tool.Bytes}},
			Rows:    []tool.Row{{Key: "orders", Cells: []string{"orders", "1048576"}}},
		},
	}, nil
}
```

[Redis](../internal/tools/redis) is a good example to read.

- **Only read.** Refuse everything that could change data before you send it, and don't use
  commands that can slow down a busy server.
- Always use `ctx`, so the work stops when the user leaves.
- The screen can call `Load` from more than one goroutine.
- Load a part at a time. `r.Offset` says how many rows to skip, and `More` says that there are more.

## 3. Add it to the list

One line in [tools.go](../internal/tools/tools.go):

```go
var All = []tool.Tool{
	postgres.Tool,
	redis.Tool,
	mysql.Tool,
}
```

Now pods with this image are recognised, get a colour, and are in the Databases page. Enter opens
them.

## 4. Test it

- Add image names to [classify_test.go](../internal/classify/classify_test.go), also ones that
  look the same but are not the server, such as an exporter.
- Test `Load` against a real server. [redis_test.go](../internal/tools/redis/redis_test.go) and
  [postgres_test.go](../internal/tools/postgres/postgres_test.go) show two ways.
- To see it in `uhoh -demo`, add a line to `workloads` in [demo.go](../internal/demo/demo.go).
