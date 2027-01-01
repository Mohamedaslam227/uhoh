package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

const (
	slowReplica = 60.0              // seconds behind that deserve attention
	farBehind   = 256 * 1024 * 1024 // the same in bytes
)

// replicasPage shows how far the copies of this server are behind. A replica can
// have its own replicas, so both parts can be there.
func (s *Session) replicasPage(ctx context.Context) (tool.Page, error) {
	self, err := s.query(ctx, `select pg_is_in_recovery()`)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{Refresh: refresh, Command: "select * from pg_stat_replication;"}
	isReplica := self[0][0] == "t"
	if isReplica {
		if err := s.aboutThisReplica(ctx, &page); err != nil {
			return tool.Page{}, err
		}
	}
	if err := s.slots(ctx, &page); err != nil {
		return tool.Page{}, err
	}

	// The columns are empty for a user who may not see them, not 0.
	rows, err := s.query(ctx, `
		select application_name, coalesce(client_addr::text, 'local'), state, sync_state,
		       pg_wal_lsn_diff(`+position+`, sent_lsn), pg_wal_lsn_diff(`+position+`, replay_lsn),
		       round(extract(epoch from replay_lag)::numeric, 1)
		from pg_stat_replication order by 6 desc nulls last, 1 limit 500`)
	if err != nil {
		return tool.Page{}, err
	}
	if len(rows) == 0 {
		page.Text = "No replica reads from this server right now."
		return page, nil
	}
	page.Grid = tool.Grid{Title: "REPLICAS OF THIS SERVER", Columns: []tool.Column{{Name: "NAME"}, {Name: "FROM"}, {Name: "STATE"}, {Name: "COMMIT WAITS FOR IT"},
		{Name: "NOT SENT", Kind: tool.Bytes}, {Name: "BEHIND", Kind: tool.Bytes}, {Name: "BEHIND FOR", Kind: tool.Seconds}}}
	for _, r := range rows {
		waits := map[string]string{"sync": "yes", "quorum": "one of a group", "potential": "not now, it is a spare", "async": "no"}[r[3]]
		if waits == "" {
			waits = r[3]
		}
		late := number(r[5]) > farBehind || number(r[6]) > slowReplica || r[2] != tool.Null && r[2] != "streaming" && r[2] != "backup"
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{r[0], r[1], r[2], waits, r[4], r[5], r[6]}, Warning: late})
	}
	page.Note = countText(len(rows), "replica", "replicas") + ", the one furthest behind is first. No time means it has caught up"
	return page, nil
}

// position is how far this server itself is. A replica has no position of its own.
const position = `(case when pg_is_in_recovery() then pg_last_wal_replay_lsn() else pg_current_wal_lsn() end)`

func (s *Session) aboutThisReplica(ctx context.Context, page *tool.Page) error {
	rows, err := s.query(ctx, `
		select coalesce((select status from pg_stat_wal_receiver limit 1), 'not connected'),
		       pg_wal_lsn_diff(pg_last_wal_receive_lsn(), pg_last_wal_replay_lsn()),
		       case when pg_last_wal_receive_lsn() = pg_last_wal_replay_lsn() then null
		            else round(extract(epoch from now() - pg_last_xact_replay_timestamp())::numeric, 1) end,
		       round(extract(epoch from now() - pg_last_xact_replay_timestamp())::numeric, 1)`)
	if err != nil {
		return err
	}
	r := rows[0]
	page.Above = append(page.Above, tool.Grid{Title: "THIS SERVER IS A REPLICA", Columns: []tool.Column{{Name: "CONNECTION TO ITS PRIMARY"},
		{Name: "RECEIVED, NOT SHOWN YET", Kind: tool.Bytes}, {Name: "BEHIND FOR", Kind: tool.Seconds}, {Name: "LAST CHANGE WAS", Kind: tool.Seconds}},
		Rows: []tool.Row{{Cells: r, Warning: r[0] != "streaming" || number(r[2]) > slowReplica}}})
	return nil
}

// slots keep files for a replica until it has read them, also when it is gone.
func (s *Session) slots(ctx context.Context, page *tool.Page) error {
	rows, err := s.query(ctx, `
		select slot_name, slot_type, case when active then 'yes' else 'no' end, pg_wal_lsn_diff(`+position+`, restart_lsn)
		from pg_replication_slots order by active, 4 desc nulls last limit 100`)
	if err != nil || len(rows) == 0 {
		return err
	}
	grid := tool.Grid{Title: "SLOTS, WHICH KEEP FILES ON DISK UNTIL THEY ARE READ", Columns: []tool.Column{{Name: "SLOT"}, {Name: "TYPE"}, {Name: "IN USE"}, {Name: "KEEPS", Kind: tool.Bytes}}}
	for _, r := range rows {
		grid.Rows = append(grid.Rows, tool.Row{Cells: r, Warning: r[2] == "no"})
	}
	page.Above = append(page.Above, grid)
	return nil
}

// lateReplicas is for the overview.
func (s *Session) lateReplicas(ctx context.Context) ([]string, error) {
	rows, err := s.query(ctx, fmt.Sprintf(`
		select application_name, pg_wal_lsn_diff(%[1]s, replay_lsn), extract(epoch from replay_lag)::bigint from pg_stat_replication
		where state <> 'backup' and (pg_wal_lsn_diff(%[1]s, replay_lsn) > %[2]d or replay_lag > interval '%.0[3]f seconds') order by 2 desc limit 3`,
		position, farBehind, slowReplica))
	var refused *pgconn.PgError
	if errors.As(err, &refused) {
		return nil, nil // some hosted servers don't have this, and the rest of the overview still works
	}
	if err != nil {
		return nil, err
	}
	var found []string
	for _, r := range rows {
		words := "replica " + r[0] + " is " + sizeText(number(r[1])) + " behind"
		if seconds := number(r[2]); seconds > slowReplica {
			words += fmt.Sprintf(", about %.0f minutes", max(1, seconds/60))
		}
		found = append(found, words+", see Replicas")
	}
	return found, nil
}
