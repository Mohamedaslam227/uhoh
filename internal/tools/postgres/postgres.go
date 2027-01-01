// Package postgres shows a Postgres server. It only reads.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

const (
	connectTimeout = 15 * time.Second
	refresh        = 5 * time.Second
)

// Session is one connection to one database.
type Session struct {
	config *pgconn.Config
	login  tool.Login
	title  string

	mu   sync.Mutex // a Postgres connection does one thing at a time
	conn *pgconn.PgConn

	statsMu      sync.Mutex
	transactions tool.Rate
}

// Open connects. A *tool.LoginError means: ask the user. Without a database name,
// it opens the biggest one, because "postgres" itself is usually empty.
func Open(ctx context.Context, dial tool.DialFunc, login tool.Login) (*Session, error) {
	// "prefer" uses encryption if the server has it. The host is only a name here,
	// because dial decides where we go.
	encryption := "prefer"
	if login.Inside {
		encryption = "disable" // a server never encrypts its own socket
	}
	config, err := pgconn.ParseConfig("host=127.0.0.1 port=5432 sslmode=" + encryption)
	if err != nil {
		return nil, fmt.Errorf("prepare the connection: %w", err)
	}
	choose := login.Database == ""
	if choose {
		login.Database = "postgres"
	}
	// Set everything, so nothing comes from PGPASSWORD or ~/.pgpass by accident.
	config.User, config.Password, config.Database = login.User, login.Password, login.Database
	config.ConnectTimeout = connectTimeout
	config.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
	config.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }
	config.RuntimeParams = map[string]string{
		"application_name":              "uhoh",
		"default_transaction_read_only": "on",    // the server itself refuses changes
		"statement_timeout":             "10000", // never keep the server busy for long
		"lock_timeout":                  "2000",
	}

	s := &Session{config: config, login: login}
	rows, err := s.query(ctx, "select current_setting('server_version')")
	if err != nil {
		return nil, loginError(err)
	}
	version, _, _ := strings.Cut(rows[0][0], " ")
	s.title = "PostgreSQL " + version
	if choose {
		s.openBiggest(ctx)
	}
	return s, nil
}

// openBiggest moves to the biggest database we may open. If that fails, we stay.
func (s *Session) openBiggest(ctx context.Context) {
	rows, err := s.query(ctx, `
		select datname from pg_database
		where datallowconn and not datistemplate and has_database_privilege(datname, 'connect')
		order by (datname = 'postgres'), pg_database_size(datname) desc limit 1`)
	if err != nil || len(rows) == 0 || rows[0][0] == s.config.Database {
		return
	}
	other := s.config.Copy()
	other.Database = rows[0][0]
	conn, err := pgconn.ConnectConfig(ctx, other)
	if err != nil {
		return
	}
	old := s.conn
	s.config, s.conn, s.login.Database = other, conn, other.Database
	old.Close(ctx)
}

func loginError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "28P01", "28000", "3D000": // wrong password, not allowed, no such database
			return &tool.LoginError{Reason: pg.Message}
		}
	}
	return err
}

func (s *Session) Title() string { return s.title }

func (s *Session) Login() tool.Login { return s.login }

func (s *Session) Tabs() []string {
	return []string{"Overview", "Tables", "Databases", "Slow queries", "Connections", "Unused indexes", "Replicas"}
}

func (s *Session) Close() {
	// Closing may wait for a running query, so the screen doesn't wait for it.
	go func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.conn != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			s.conn.Close(ctx)
		}
	}()
}

// query runs one statement. Every value comes back as text, the way psql shows
// it, so all types work, including ones from extensions.
func (s *Session) query(ctx context.Context, sql string, args ...string) ([][]string, error) {
	result, err := s.run(ctx, sql, args...)
	return result.rows, err
}

type result struct {
	columns []tool.Column
	rows    [][]string
}

func (s *Session) run(ctx context.Context, sql string, args ...string) (result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connect(ctx); err != nil {
		return result{}, err
	}
	return s.exec(ctx, sql, args...)
}

// connect opens the connection, also again after it broke.
func (s *Session) connect(ctx context.Context) error {
	if s.conn != nil && !s.conn.IsClosed() {
		return nil
	}
	conn, err := pgconn.ConnectConfig(ctx, s.config)
	if err != nil {
		return err
	}
	s.conn = conn
	return nil
}

func (s *Session) exec(ctx context.Context, sql string, args ...string) (result, error) {
	values := make([][]byte, len(args))
	for i, a := range args {
		values[i] = []byte(a)
	}
	reader := s.conn.ExecParams(ctx, sql, values, nil, nil, nil)
	var r result
	for _, f := range reader.FieldDescriptions() {
		r.columns = append(r.columns, tool.Column{Name: f.Name, Kind: kindOf(f.DataTypeOID)})
	}
	for reader.NextRow() {
		row := make([]string, len(reader.Values()))
		for i, v := range reader.Values() {
			row[i] = tool.Null
			if v != nil {
				row[i] = string(v)
			}
		}
		r.rows = append(r.rows, row)
		if len(r.rows) >= maxRows {
			break
		}
	}
	if len(r.rows) >= maxRows {
		// Don't read a million rows. Dropping the connection stops the server too.
		s.conn.Close(ctx)
		return r, nil
	}
	_, err := reader.Close()
	return r, err
}

// maxRows protects us from a query like "select * from everything".
const maxRows = 5000

// readingWords are the only ways to start a query. Inside a pod we are often the
// administrator, who could otherwise run programs with COPY, even when only reading.
var readingWords = regexp.MustCompile(`(?is)^(\s|\(|--[^\n]*\n|/\*.*?\*/)*(select|with|table|values|show|explain)\b`)

// typed runs a query from the user, in a transaction that can't change data.
func (s *Session) typed(ctx context.Context, sql string) (result, error) {
	if !readingWords.MatchString(sql) {
		return result{}, errors.New("uhoh only reads, so a query starts with select, with, table, values, show or explain")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connect(ctx); err != nil {
		return result{}, err
	}
	if _, err := s.exec(ctx, "begin transaction read only"); err != nil {
		return result{}, err
	}
	// ExecParams accepts only one statement, so "rollback; delete ..." fails.
	r, err := s.exec(ctx, sql)
	if !s.conn.IsClosed() {
		// A fresh start each time, whatever the query changed in this connection.
		if _, e := s.exec(ctx, "rollback"); e == nil {
			_, e = s.exec(ctx, "set session default_transaction_read_only = on")
			err = errors.Join(err, e)
		}
	}
	return r, err
}

func kindOf(oid uint32) tool.Kind {
	switch oid {
	case 20, 21, 23, 26, 700, 701, 1700: // the number types
		return tool.Number
	}
	return tool.Text
}

// explain makes common errors understandable.
func explain(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch pg.Code {
	case "57014":
		return errors.New("this took more than 10 seconds, so I stopped it")
	case "55P03":
		return errors.New("this is locked by another connection, see Connections")
	case "42501":
		return errors.New("this user has no permission: " + pg.Message)
	case "25006":
		return errors.New("uhoh only reads: " + pg.Message)
	}
	return errors.New(pg.Message)
}
