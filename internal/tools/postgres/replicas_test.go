package postgres

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// The replica of testServer. It needs its own address:
//
//	docker network create uhoh-net, and start the server of testServer with --network uhoh-net --name uhoh-pg
//	docker exec uhoh-pg sh -c 'echo "host replication all all scram-sha-256" >> $PGDATA/pg_hba.conf; su postgres -c "pg_ctl reload"'
//	docker run --rm -d --network uhoh-net -u postgres -e PGPASSWORD=right -p 127.0.0.1:5417:5432 --entrypoint sh postgres:16-alpine \
//	  -c 'pg_basebackup -h uhoh-pg -U postgres -D /tmp/b -R -C -S copy1 -X stream && exec postgres -D /tmp/b'
//	UHOH_TEST_POSTGRES=127.0.0.1:5416 UHOH_TEST_REPLICA=127.0.0.1:5417 go test ./internal/tools/postgres
func TestReplicas(t *testing.T) {
	admin, dial := testServer(t)
	address := os.Getenv("UHOH_TEST_REPLICA")
	if address == "" {
		t.Skip("set UHOH_TEST_REPLICA to run this")
	}
	open := func(dial tool.DialFunc) *Session {
		t.Helper()
		s, err := Open(t.Context(), dial, tool.Login{User: "postgres", Password: "right", Database: "postgres"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	load := func(s *Session, tab string) tool.Page {
		t.Helper()
		page, err := s.Load(t.Context(), tool.Request{Tab: tab})
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range append([]tool.Grid{page.Grid}, page.Above...) {
			for _, r := range g.Rows {
				if len(r.Cells) != len(g.Columns) {
					t.Fatalf("%s: %d cells for %d columns", g.Title, len(r.Cells), len(g.Columns))
				}
			}
		}
		return page
	}
	primary := open(dial)
	replica := open(func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "tcp", address) })

	page := load(primary, "Replicas")
	if len(page.Grid.Rows) != 1 || page.Grid.Rows[0].Cells[2] != "streaming" || page.Grid.Rows[0].Cells[3] != "no" {
		t.Fatalf("replicas: %+v", page)
	}
	if len(page.Above) != 1 || page.Above[0].Rows[0].Cells[0] != "copy1" || page.Above[0].Rows[0].Warning {
		t.Errorf("slots: %+v", page.Above)
	}

	// Stop showing changes on the replica, so it falls behind.
	pause := func(sql string) {
		t.Helper()
		if _, err := replica.query(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	pause("select pg_wal_replay_pause()")
	defer pause("select pg_wal_replay_resume()")
	admin(`drop table if exists much; create table much as select repeat('x', 1000) v from generate_series(1, 20000)`)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		page = load(primary, "Replicas")
		if behind := number(page.Grid.Rows[0].Cells[5]); behind > 10_000_000 {
			break
		} else if time.Now().After(end) {
			t.Fatalf("only %.0f bytes behind", behind)
		}
	}
	if behind := number(page.Grid.Rows[0].Cells[5]); behind < farBehind {
		late, err := primary.lateReplicas(t.Context())
		if err != nil || len(late) != 0 {
			t.Errorf("%.0f bytes is not late: %q %v", behind, late, err)
		}
	}
	page = load(replica, "Replicas")
	if page.Above[0].Title != "THIS SERVER IS A REPLICA" || number(page.Above[0].Rows[0].Cells[1]) < 1_000_000 || page.Above[0].Rows[0].Cells[2] == tool.Null {
		t.Errorf("on the replica: %+v", page.Above)
	}
	if !strings.Contains(page.Text, "No replica reads") {
		t.Errorf("text: %q", page.Text)
	}
	load(replica, "Overview")
	load(replica, "Unused indexes")
}
