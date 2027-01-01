package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// unusedIndexes lists the indexes that no query has used, biggest first. An index
// that keeps values unique does its work without being read, so it is not here.
func (s *Session) unusedIndexes(ctx context.Context) (tool.Page, error) {
	sql := func(size string) string {
		return `
		select st.indexrelname, st.schemaname || '.' || st.relname, ` + size + `,
		       t.n_tup_ins + t.n_tup_upd + t.n_tup_del,
		       case when not i.indisvalid then 'building it failed, or is not done'
		            when p.inhparent is not null then 'part of ' || p.inhparent::regclass else '' end,
		       pg_get_indexdef(i.indexrelid)
		from pg_stat_user_indexes st join pg_index i on i.indexrelid = st.indexrelid
		join pg_class c on c.oid = i.indexrelid
		left join pg_stat_user_tables t on t.relid = st.relid
		left join pg_inherits p on p.inhrelid = i.indexrelid
		where st.idx_scan = 0 and not i.indisunique and not i.indisexclusion and not i.indisreplident
		order by 3 desc, 2, 1 limit 2000`
	}
	rows, err := s.query(ctx, sql("pg_relation_size(c.oid)"))
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "55P03" { // a table is locked, so use the size of the last vacuum
		rows, err = s.query(ctx, sql("c.relpages * 8192::bigint"))
	}
	if err != nil {
		return tool.Page{}, err
	}
	// Without a reset, Postgres counts from the day the database was made.
	since, err := s.query(ctx, `select to_char(stats_reset, 'YYYY-MM-DD'), extract(epoch from now() - stats_reset)::bigint, pg_is_in_recovery(),
		(select count(*) from pg_stat_replication) from pg_stat_database where datname = current_database()`)
	if err != nil {
		return tool.Page{}, err
	}

	page := tool.Page{Refresh: 4 * refresh, Command: "select * from pg_stat_user_indexes where idx_scan = 0;"}
	counted := "since this database was made"
	young := false
	if len(since) > 0 && since[0][0] != tool.Null {
		counted = "since " + since[0][0]
		young = number(since[0][1]) < 7*24*3600
	}
	if len(rows) == 0 {
		page.Text = "Every index was used " + counted + ".\n\nIndexes that keep values unique are not checked, because they are needed anyway."
		return page, nil
	}
	page.Grid.Columns = []tool.Column{{Name: "INDEX"}, {Name: "TABLE"}, {Name: "SIZE", Kind: tool.Bytes},
		{Name: "WRITES TO TABLE", Kind: tool.Count}, {Name: "NOTE"}, {Name: "DEFINITION"}}
	total := 0.0
	for _, r := range rows {
		total += number(r[2])
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: r})
	}
	page.Note = fmt.Sprintf("%s in %s, not used %s", sizeText(total), countText(len(rows), "index", "indexes"), counted)
	switch {
	case young:
		page.Note += ". That is short: a monthly job may still need them"
	case len(since) > 0 && since[0][2] == "t":
		page.Note += " on this replica. Check the primary too"
	case len(since) > 0 && number(since[0][3]) > 0:
		page.Note += ". Check the replicas too, each counts its own"
	}
	return page, nil
}

func countText(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func sizeText(n float64) string {
	for _, unit := range []string{"B", "KB", "MB"} {
		if n < 1024 {
			return fmt.Sprintf("%.0f %s", n, unit)
		}
		n /= 1024
	}
	return fmt.Sprintf("%.1f GB", n)
}
