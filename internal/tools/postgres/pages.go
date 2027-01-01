package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

const (
	pageSize  = 100
	cellLimit = 1000 // letters of one value. More is cut, so a huge file is not downloaded.
)

// Load reads one page.
func (s *Session) Load(ctx context.Context, r tool.Request) (tool.Page, error) {
	var page tool.Page
	var err error
	switch {
	case r.Query != "":
		page, err = s.queryPage(ctx, r.Query)
	case len(r.Path) > 0 && r.Structure:
		page, err = s.structure(ctx, r.Path[0])
	case len(r.Path) > 0: // from Tables or the overview
		page, err = s.rows(ctx, r)
	case r.Tab == "Tables":
		page, err = s.tables(ctx)
	case r.Tab == "Databases":
		page, err = s.databases(ctx)
	case r.Tab == "Slow queries":
		page, err = s.slowQueries(ctx)
	case r.Tab == "Unused indexes":
		page, err = s.unusedIndexes(ctx)
	case r.Tab == "Replicas":
		page, err = s.replicasPage(ctx)
	case r.Tab == "Connections":
		page, err = s.connections(ctx)
	default:
		page, err = s.overview(ctx)
	}
	if err != nil {
		return tool.Page{}, explain(err)
	}
	return page, nil
}

func number(s string) float64 {
	n, _ := strconv.ParseFloat(s, 64)
	return n
}

func (s *Session) overview(ctx context.Context) (tool.Page, error) {
	rows, err := s.query(ctx, `
		select (select count(*) from pg_stat_activity where backend_type = 'client backend'),
		       current_setting('max_connections'),
		       sum(xact_commit + xact_rollback), sum(blks_hit), sum(blks_read),
		       pg_database_size(current_database()),
		       extract(epoch from now() - pg_postmaster_start_time())::bigint,
		       pg_is_in_recovery(), sum(deadlocks)
		from pg_stat_database`)
	if err != nil {
		return tool.Page{}, err
	}
	v := rows[0]
	used, most, hit, read := number(v[0]), number(v[1]), number(v[3]), number(v[4])

	s.statsMu.Lock()
	speed, known := s.transactions.Add(number(v[2]), time.Now())
	trend := append([]float64(nil), s.transactions.Trend...)
	s.statsMu.Unlock()
	speedWords := "measuring…"
	if known {
		speedWords = fmt.Sprintf("%.0f a second", speed)
	}
	cached := -1.0
	if hit+read > 0 {
		cached = hit / (hit + read)
	}
	role := "primary"
	if v[7] == "t" {
		role = "replica, read-only copy"
	}

	page := tool.Page{
		Gauges: []tool.Gauge{
			{Name: "Connections", Full: used / max(1, most), Words: fmt.Sprintf("%.0f of %.0f", used, most)},
			{Name: "From memory", Full: -1, Words: percent(cached) + " of reads did not need the disk"},
			{Name: "Transactions", Full: -1, Words: speedWords, Trend: trend},
			{Name: "Role", Full: -1, Words: role + ", running for " + (time.Duration(number(v[6])) * time.Second).String()},
		},
		Command: "select * from pg_stat_activity;", Refresh: refresh,
	}
	if page.Problems, err = s.problems(ctx, used, most); err != nil {
		return tool.Page{}, err
	}
	tables, err := s.tables(ctx)
	if err != nil {
		return tool.Page{}, err
	}
	page.Grid = tables.Grid
	page.Grid.Title = "BIGGEST TABLES"
	page.Grid.Rows = page.Grid.Rows[:min(10, len(page.Grid.Rows))]
	page.CanOpen = true
	page.Note = "database " + s.config.Database
	return page, nil
}

func percent(share float64) string {
	if share < 0 {
		return "?"
	}
	return fmt.Sprintf("%.1f%%", share*100)
}

// problems are the things that usually hurt a Postgres server.
func (s *Session) problems(ctx context.Context, used, most float64) ([]string, error) {
	rows, err := s.query(ctx, `
		select (select count(*) from pg_stat_activity where state = 'active' and pid <> pg_backend_pid()
		          and backend_type = 'client backend' and now() - query_start > interval '5 minutes'),
		       (select count(*) from pg_stat_activity where state like 'idle in transaction%' and now() - state_change > interval '5 minutes'),
		       (select count(*) from pg_stat_activity where wait_event_type = 'Lock'),
		       (select max(age(datfrozenxid)) from pg_database),
		       (select count(*) from pg_replication_slots where not active),
		       (select string_agg(relname, ', ') from (select relname from pg_stat_user_tables
		          where n_dead_tup > 10000 and n_dead_tup > n_live_tup * 0.2 order by n_dead_tup desc limit 3) t)`)
	if err != nil {
		return nil, err
	}
	v := rows[0]
	var found []string
	add := func(when bool, format string, args ...any) {
		if when {
			found = append(found, fmt.Sprintf(format, args...))
		}
	}
	add(used >= most*0.8, "connections are nearly full: %.0f of %.0f", used, most)
	add(number(v[2]) > 0, "%s waiting for a lock, see Connections", v[2])
	add(number(v[0]) > 0, "%s running for more than 5 minutes", v[0])
	add(number(v[1]) > 0, "%s opened a transaction and forgot it, which holds locks and blocks cleaning", v[1])
	add(number(v[3]) > 1_000_000_000, "transaction numbers are running out (%s of 2 billion), check autovacuum", v[3])
	add(number(v[4]) > 0, "%s replication slot without a reader, which can fill the disk", v[4])
	add(v[5] != tool.Null, "many deleted rows not cleaned up yet: %s", v[5])
	late, err := s.lateReplicas(ctx)
	return append(found, late...), err
}

const (
	exactSizes = "pg_total_relation_size(c.oid), pg_indexes_size(c.oid)"
	// These never wait for a lock, but are only as new as the last vacuum.
	roughSizes = `((c.relpages + coalesce((select sum(i.relpages) from pg_index x join pg_class i on i.oid = x.indexrelid where x.indrelid = c.oid), 0)) * 8192::bigint),
	              (coalesce((select sum(i.relpages) from pg_index x join pg_class i on i.oid = x.indexrelid where x.indrelid = c.oid), 0) * 8192::bigint)`
)

func (s *Session) tables(ctx context.Context) (tool.Page, error) {
	sql := func(sizes string) string {
		return `
		select format('%I.%I', n.nspname, c.relname), n.nspname, c.relname,
		       case c.relkind when 'r' then 'table' when 'p' then 'partitioned' when 'v' then 'view' when 'm' then 'saved view' else 'foreign' end,
		       case when c.relkind in ('v', 'f') or c.reltuples < 0 then null else c.reltuples::bigint end,
		       ` + sizes + `,
		       st.n_dead_tup, extract(epoch from now() - greatest(st.last_vacuum, st.last_autovacuum))::bigint
		from pg_class c join pg_namespace n on n.oid = c.relnamespace
		left join pg_stat_user_tables st on st.relid = c.oid
		where c.relkind in ('r', 'p', 'v', 'm', 'f') and n.nspname <> 'information_schema' and n.nspname !~ '^pg_'
		order by 6 desc, 2, 3 limit 5000`
	}
	rows, err := s.query(ctx, sql(exactSizes))
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "55P03" { // a table is locked, for example by a migration
		rows, err = s.query(ctx, sql(roughSizes))
	}
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Columns: []tool.Column{
			{Name: "SCHEMA"}, {Name: "NAME"}, {Name: "TYPE"}, {Name: "ROWS (ABOUT)", Kind: tool.Count},
			{Name: "SIZE", Kind: tool.Bytes}, {Name: "INDEXES", Kind: tool.Bytes},
			{Name: "DELETED ROWS", Kind: tool.Count}, {Name: "CLEANED AGO", Kind: tool.Seconds},
		}},
		CanOpen: true, Command: `\dt+ *.*`, Refresh: 4 * refresh,
		Note: fmt.Sprintf("%d tables in database %s", len(rows), s.config.Database),
	}
	for _, r := range rows {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Key: r[0], Cells: r[1:]})
	}
	return page, nil
}

// rows shows what is in a table, 100 rows at a time.
func (s *Session) rows(ctx context.Context, r tool.Request) (tool.Page, error) {
	table := r.Path[0]
	columns, err := s.query(ctx, `
		select quote_ident(a.attname), a.attname, a.atttypid,
		       coalesce(array_position(i.indkey::int2[], a.attnum), -1)
		from pg_attribute a left join pg_index i on i.indrelid = a.attrelid and i.indisprimary
		where a.attrelid = $1::regclass and a.attnum > 0 and not a.attisdropped order by a.attnum`, table)
	if err != nil {
		return tool.Page{}, err
	}
	if len(columns) == 0 {
		return tool.Page{Text: "This table has no columns."}, nil
	}

	var selected, primary []string
	order := ""
	grid := tool.Grid{}
	for _, c := range columns {
		oid, _ := strconv.ParseUint(c[2], 10, 32)
		grid.Columns = append(grid.Columns, tool.Column{Name: c[1], Kind: kindOf(uint32(oid))})
		selected = append(selected, fmt.Sprintf("left(t.%s::text, %d)", c[0], cellLimit))
		if c[1] == r.Sort {
			order = "t." + c[0]
			if r.Desc {
				order += " desc nulls last"
			}
		}
		if number(c[3]) >= 0 {
			primary = append(primary, "t."+c[0])
		}
	}
	// Without an order, the next 100 rows could repeat some of these.
	if len(primary) > 0 {
		order = strings.TrimPrefix(order+", "+strings.Join(primary, ", "), ", ")
	}

	// The table and column names were quoted by the server. The find text is a
	// parameter, so it can never become part of the statement.
	sql, where, args := "select "+strings.Join(selected, ", ")+" from "+table+" t", "", []string(nil)
	if r.Find != "" {
		where = " where t::text ilike $1"
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(r.Find)+"%")
	}
	if order != "" {
		order = " order by " + order
	}
	limit := fmt.Sprintf(" limit %d offset %d", pageSize+1, r.Offset)
	rows, err := s.query(ctx, sql+where+order+limit, args...)
	if err != nil {
		return tool.Page{}, err
	}

	page := tool.Page{Grid: grid, More: len(rows) > pageSize, HasStructure: true, SortOnServer: true, FindOnServer: true}
	for _, cells := range rows[:min(len(rows), pageSize)] {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: cells})
	}
	if r.Find != "" {
		where = " where t::text ilike '" + strings.ReplaceAll(args[0], "'", "''") + "'"
	}
	page.Command = "select * from " + table + " t" + where + order + fmt.Sprintf(" limit %d;", pageSize)
	return page, nil
}

func (s *Session) structure(ctx context.Context, table string) (tool.Page, error) {
	columns, err := s.query(ctx, `
		select a.attname, format_type(a.atttypid, a.atttypmod), case when a.attnotnull then 'no' else 'yes' end,
		       coalesce(pg_get_expr(d.adbin, d.adrelid), ''),
		       coalesce((select string_agg(case x.contype when 'p' then 'primary key' when 'u' then 'unique'
		                   else 'refers to ' || x.confrelid::regclass end, ', ')
		                 from pg_constraint x where x.conrelid = a.attrelid and x.contype in ('p', 'u', 'f') and a.attnum = any(x.conkey)), '')
		from pg_attribute a left join pg_attrdef d on d.adrelid = a.attrelid and d.adnum = a.attnum
		where a.attrelid = $1::regclass and a.attnum > 0 and not a.attisdropped order by a.attnum`, table)
	if err != nil {
		return tool.Page{}, err
	}
	indexes, err := s.query(ctx, `
		select c.relname, c.relpages * 8192::bigint, coalesce(st.idx_scan, 0), pg_get_indexdef(i.indexrelid)
		from pg_index i join pg_class c on c.oid = i.indexrelid
		left join pg_stat_user_indexes st on st.indexrelid = i.indexrelid
		where i.indrelid = $1::regclass order by 1`, table)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Title: "COLUMNS", Columns: []tool.Column{
			{Name: "NAME"}, {Name: "TYPE"}, {Name: "CAN BE NULL"}, {Name: "DEFAULT"}, {Name: "KEY"}}},
		HasStructure: true, Command: `\d ` + table,
		Note: "an index with 0 uses only costs space and slows down writes",
	}
	for _, c := range columns {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: c})
	}
	if len(indexes) > 0 {
		above := tool.Grid{Title: "INDEXES", Columns: []tool.Column{
			{Name: "NAME"}, {Name: "SIZE", Kind: tool.Bytes}, {Name: "USES", Kind: tool.Count}, {Name: "DEFINITION"}}}
		for _, i := range indexes {
			above.Rows = append(above.Rows, tool.Row{Cells: i, Warning: i[2] == "0"})
		}
		page.Above = append(page.Above, above)
	}
	return page, nil
}

func (s *Session) databases(ctx context.Context) (tool.Page, error) {
	rows, err := s.query(ctx, `
		select d.datname, pg_get_userbyid(d.datdba),
		       case when has_database_privilege(d.datname, 'connect') then pg_database_size(d.datname) end,
		       st.numbackends, st.xact_commit, st.deadlocks
		from pg_database d left join pg_stat_database st on st.datid = d.oid
		where d.datallowconn and not d.datistemplate order by 3 desc nulls last`)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Columns: []tool.Column{
			{Name: "NAME"}, {Name: "OWNER"}, {Name: "SIZE", Kind: tool.Bytes}, {Name: "CONNECTIONS", Kind: tool.Count},
			{Name: "TRANSACTIONS", Kind: tool.Count}, {Name: "DEADLOCKS", Kind: tool.Count}}},
		CanOpen: true, OpensDatabase: true, Command: `\l+`, Refresh: 4 * refresh,
		Note: "you are in " + s.config.Database + ", enter goes to another one",
	}
	for _, r := range rows {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Key: r[0], Cells: r})
	}
	return page, nil
}

func (s *Session) slowQueries(ctx context.Context) (tool.Page, error) {
	page := tool.Page{Refresh: 2 * refresh, Command: "select * from pg_stat_statements order by total_exec_time desc;"}
	installed, err := s.query(ctx, `select quote_ident(n.nspname) from pg_extension e join pg_namespace n on n.oid = e.extnamespace where extname = 'pg_stat_statements'`)
	if err != nil {
		return page, err
	}
	if len(installed) == 0 {
		page.Text = "This database keeps no history of slow queries.\n\n" +
			"Postgres can do it with its own extension, pg_stat_statements. An admin needs to:\n" +
			"  1. add pg_stat_statements to shared_preload_libraries and restart Postgres\n" +
			"  2. run: create extension pg_stat_statements;\n\n" +
			"What runs right now is in Connections."
		return page, nil
	}
	var rows [][]string
	for _, name := range []string{"exec_time", "time"} { // Postgres 13 renamed these
		rows, err = s.query(ctx, fmt.Sprintf(`
			select query, calls, total_%[1]s / 1000, mean_%[1]s / 1000, max_%[1]s / 1000,
			       round((100 * total_%[1]s / nullif(sum(total_%[1]s) over (), 0))::numeric, 1), rows
			from %[2]s.pg_stat_statements where dbid = (select oid from pg_database where datname = current_database())
			order by total_%[1]s desc limit 200`, name, installed[0][0]))
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42703" {
			break
		}
	}
	if err != nil {
		return page, err
	}
	page.Grid.Columns = []tool.Column{{Name: "QUERY"}, {Name: "TIMES RUN", Kind: tool.Count}, {Name: "TOTAL", Kind: tool.Seconds},
		{Name: "AVERAGE", Kind: tool.Seconds}, {Name: "SLOWEST", Kind: tool.Seconds}, {Name: "% OF ALL", Kind: tool.Number}, {Name: "ROWS", Kind: tool.Count}}
	for _, r := range rows {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: r, Warning: number(r[3]) >= 1})
	}
	page.Note = "the queries that cost the most time are first"
	return page, nil
}

func (s *Session) connections(ctx context.Context) (tool.Page, error) {
	rows, err := s.query(ctx, `
		select pid, usename, datname, application_name, coalesce(host(client_addr), 'local'), state,
		       extract(epoch from now() - case when state = 'active' then query_start else state_change end),
		       case when wait_event_type = 'Lock' then array_to_string(pg_blocking_pids(pid), ', ') end, query
		from pg_stat_activity where backend_type = 'client backend' and pid <> pg_backend_pid()
		order by (wait_event_type = 'Lock') desc nulls last, (state = 'active') desc nulls last, (state = 'idle') nulls last, 7 desc nulls last limit 2000`)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Columns: []tool.Column{{Name: "PID", Kind: tool.Number}, {Name: "USER"}, {Name: "DATABASE"}, {Name: "APP"}, {Name: "FROM"},
			{Name: "STATE"}, {Name: "SINCE", Kind: tool.Seconds}, {Name: "BLOCKED BY"}, {Name: "QUERY"}}},
		Command: "select * from pg_stat_activity;", Refresh: refresh,
		Note: fmt.Sprintf("%d connections, waiting and busy ones first", len(rows)),
	}
	for _, r := range rows {
		forgotten := strings.HasPrefix(r[5], "idle in transaction") && number(r[6]) > 300
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: r, Warning: r[7] != tool.Null || forgotten})
	}
	return page, nil
}

func (s *Session) queryPage(ctx context.Context, sql string) (tool.Page, error) {
	r, err := s.typed(ctx, sql)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{Grid: tool.Grid{Columns: r.columns}, Command: strings.TrimRight(sql, "; ") + ";", Note: fmt.Sprintf("%d rows", len(r.rows))}
	if len(r.rows) >= maxRows {
		page.Note = fmt.Sprintf("the first %d rows, there are more", maxRows)
	}
	for _, cells := range r.rows {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: cells})
	}
	if len(r.columns) == 0 {
		page.Text = "Done. This statement returns no rows."
	}
	return page, nil
}
