package postgres

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// testServer uses an empty, temporary Postgres. The tests change it, so never give
// them a real one:
//
//	docker run --rm -d -e POSTGRES_PASSWORD=right -p 127.0.0.1:5416:5432 postgres:16-alpine -c shared_preload_libraries=pg_stat_statements
//	UHOH_TEST_POSTGRES=127.0.0.1:5416 go test ./internal/tools/postgres
func testServer(t *testing.T) (admin func(sql string), dial tool.DialFunc) {
	t.Helper()
	address := os.Getenv("UHOH_TEST_POSTGRES")
	if address == "" {
		t.Skip("set UHOH_TEST_POSTGRES to run this")
	}
	host, port, _ := net.SplitHostPort(address)
	dial = func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	return func(sql string) {
		t.Helper()
		cmd := exec.Command("psql", "-h", host, "-p", port, "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-c", sql)
		cmd.Env = append(os.Environ(), "PGPASSWORD=right")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", sql, err, out)
		}
	}, dial
}

func TestPostgres(t *testing.T) {
	admin, dial := testServer(t)
	admin(`drop schema if exists "Odd ""Name" cascade; drop table if exists big; drop extension if exists pg_stat_statements`)
	admin(`drop database if exists other`)
	admin(`create schema "Odd ""Name"`)
	admin(`create table "Odd ""Name"."my.table" (id int primary key, "User Name" text, note text, data jsonb)`)
	admin(`insert into "Odd ""Name"."my.table" select i, 'user ' || i, case when i % 2 = 0 then 'even 100%' end, '{"a": 1}' from generate_series(1, 250) i`)
	admin(`create table big (v text)`)
	admin(`insert into big values (repeat('x', 5000000))`)
	admin(`create extension pg_stat_statements`)
	admin(`create database other`)
	admin(`analyze`)
	good := tool.Login{User: "postgres", Password: "right", Database: "postgres"}

	t.Run("asks for a login", func(t *testing.T) {
		t.Setenv("PGPASSWORD", "right") // must not be used
		for _, login := range []tool.Login{{User: "postgres", Database: "postgres"}, {User: "postgres", Password: "wrong", Database: "postgres"},
			{User: "nobody", Password: "x", Database: "postgres"}, {User: "postgres", Password: "right", Database: "missing"}} {
			_, err := Open(t.Context(), dial, login)
			var needs *tool.LoginError
			if !errors.As(err, &needs) {
				t.Errorf("%+v: got %v, want a login error", login, err)
			}
		}
	})

	s, err := Open(t.Context(), dial, good)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	load := func(r tool.Request) tool.Page {
		t.Helper()
		page, err := s.Load(t.Context(), r)
		if err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
		for _, row := range page.Grid.Rows {
			if len(row.Cells) != len(page.Grid.Columns) {
				t.Fatalf("%+v: %d cells for %d columns", r, len(row.Cells), len(page.Grid.Columns))
			}
		}
		return page
	}
	odd := []string{`"Odd ""Name"."my.table"`}

	t.Run("every page loads", func(t *testing.T) {
		for _, tab := range s.Tabs() {
			page := load(tool.Request{Tab: tab})
			alone := os.Getenv("UHOH_TEST_REPLICA") == "" && strings.HasPrefix(page.Text, "No replica reads from this server")
			if page.Text != "" && !alone && !strings.HasPrefix(page.Text, "Every index was used") {
				t.Errorf("%s: %s", tab, page.Text)
			}
		}
		if page := load(tool.Request{Tab: "Overview"}); len(page.Problems) != 0 {
			t.Errorf("problems on a fresh server: %q", page.Problems)
		}
	})
	t.Run("rows", func(t *testing.T) {
		tables := load(tool.Request{Tab: "Tables"})
		if !slices.ContainsFunc(tables.Grid.Rows, func(r tool.Row) bool { return r.Key == odd[0] }) {
			t.Fatalf("table is missing: %+v", tables.Grid.Rows)
		}
		seen := map[string]bool{}
		for offset, more := 0, true; more; offset += 100 {
			page := load(tool.Request{Tab: "Tables", Path: odd, Offset: offset})
			for _, r := range page.Grid.Rows {
				seen[r.Cells[0]] = true
			}
			more = page.More
		}
		if len(seen) != 250 {
			t.Errorf("saw %d rows, want 250", len(seen))
		}
		first := load(tool.Request{Tab: "Tables", Path: odd, Sort: "id", Desc: true}).Grid.Rows[0].Cells
		if first[0] != "250" || first[2] != "even 100%" || first[3] != `{"a": 1}` {
			t.Errorf("sorted: %q", first)
		}
		if first := load(tool.Request{Tab: "Tables", Path: odd}).Grid.Rows[0].Cells; first[2] != tool.Null {
			t.Errorf("null is shown as %q", first[2])
		}
		if n := len(load(tool.Request{Tab: "Tables", Path: odd, Find: "USER 25"}).Grid.Rows); n != 2 { // 25 and 250
			t.Errorf("found %d rows, want 2", n)
		}
		if n := len(load(tool.Request{Tab: "Tables", Path: odd, Find: "'; drop table big; --"}).Grid.Rows); n != 0 {
			t.Errorf("found %d rows", n)
		}
		if n := len(load(tool.Request{Tab: "Tables", Path: []string{"public.big"}}).Grid.Rows[0].Cells[0]); n != cellLimit {
			t.Errorf("downloaded %d letters of a huge value", n)
		}
		load(tool.Request{Tab: "Tables", Path: odd, Structure: true})
	})
	t.Run("only reads", func(t *testing.T) {
		for _, sql := range []string{"delete from big", "drop table big", "rollback; delete from big",
			"set default_transaction_read_only = off", "delete from big", "commit", "delete from big",
			"set session characteristics as transaction read write", "delete from big", "begin read write", "delete from big"} {
			s.Load(t.Context(), tool.Request{Query: sql})
		}
		if got := load(tool.Request{Query: "select count(*) from big;"}).Grid.Rows[0].Cells[0]; got != "1" {
			t.Errorf("big has %s rows, want 1", got)
		}
		if _, err := s.Load(t.Context(), tool.Request{Query: "delete from big"}); err == nil || !strings.Contains(err.Error(), "only reads") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("huge results are cut", func(t *testing.T) {
		if n := len(load(tool.Request{Query: "select generate_series(1, 100000000)"}).Grid.Rows); n != maxRows {
			t.Errorf("%d rows", n)
		}
		load(tool.Request{Tab: "Overview"}) // the connection comes back
	})
	t.Run("unused indexes", func(t *testing.T) {
		admin(`drop table if exists parts, shops`)
		admin(`create table shops (id int primary key, mail text unique, city text, name text)`)
		admin(`insert into shops select i, 'mail ' || i, 'city ' || i, 'name ' || i from generate_series(1, 5000) i`)
		admin(`create index shops_city on shops (city)`)
		admin(`create index shops_name on shops (name)`)
		admin(`create table parts (id int, kind text) partition by range (id)`)
		admin(`create table parts_1 partition of parts for values from (1) to (100)`)
		admin(`create index parts_kind on parts (kind)`)
		admin(`set enable_seqscan = off; select * from shops where name = 'name 7'; select pg_stat_force_next_flush()`)
		page := load(tool.Request{Tab: "Unused indexes"})
		found := map[string][]string{}
		for _, r := range page.Grid.Rows {
			found[r.Cells[0]] = r.Cells
		}
		if c := found["shops_city"]; c == nil || c[1] != "public.shops" || number(c[2]) < 100_000 || c[3] != "5000" || !strings.Contains(c[5], "(city)") {
			t.Errorf("shops_city: %q", c)
		}
		for _, name := range []string{"shops_name", "shops_pkey", "shops_mail_key"} {
			if found[name] != nil {
				t.Errorf("%s is used or needed", name)
			}
		}
		if c := found["parts_1_kind_idx"]; c == nil || c[4] != "part of parts_kind" {
			t.Errorf("partition: %q", c)
		}
		if !strings.Contains(page.Note, "not used since") {
			t.Error(page.Note)
		}
	})
	t.Run("locked table", func(t *testing.T) {
		blocker, err := Open(t.Context(), dial, good)
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		blocker.mu.Lock()
		blocker.exec(t.Context(), "begin read write")
		blocker.exec(t.Context(), "lock table big in access exclusive mode")
		blocker.mu.Unlock()
		load(tool.Request{Tab: "Tables"})
		_, err = s.Load(t.Context(), tool.Request{Tab: "Tables", Path: []string{"public.big"}})
		if err == nil || !strings.Contains(err.Error(), "locked") {
			t.Errorf("got %v", err)
		}
	})
}
