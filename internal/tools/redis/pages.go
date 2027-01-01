package redis

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

const (
	pageSize   = 100
	textLimit  = 100_000 // letters of one value
	maxStreams = 200
	quick      = 2 * time.Second
	scanning   = 300 * time.Millisecond // pause while a scan is not done
)

// Load reads one page.
func (s *Session) Load(ctx context.Context, r tool.Request) (tool.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var page tool.Page
	var err error
	switch {
	case r.Tab == "Streams" && len(r.Path) > 0:
		page, err = s.stream(ctx, r.Path[0])
	case r.Tab == "Streams":
		page, err = s.streamsPage(ctx, r.Fresh)
	case r.Tab == "Keys":
		page, err = s.keysPage(ctx, r)
	case (r.Tab == "Biggest keys" || r.Tab == "Never expire") && len(r.Path) > 0:
		page, err = s.value(ctx, strings.TrimPrefix(r.Path[0], oneKey))
	case r.Tab == "Biggest keys":
		page, err = s.biggestKeys(ctx, r.Fresh)
	case r.Tab == "Never expire":
		page, err = s.neverExpire(ctx, r.Fresh)
	case r.Tab == "Databases":
		page, err = s.databases(ctx)
	case r.Tab == "Slow log":
		page, err = s.slowLog(ctx)
	case r.Tab == "Clients":
		page, err = s.clients(ctx)
	case len(r.Path) > 0:
		page, err = s.stream(ctx, r.Path[0]) // opened from the overview
	default:
		page, err = s.overview(ctx)
	}
	if err != nil && strings.HasPrefix(err.Error(), "NOPERM") {
		err = errors.New("this user has no permission: " + strings.TrimPrefix(err.Error(), "NOPERM "))
	}
	return page, err
}

func number(s string) float64 {
	n, _ := strconv.ParseFloat(s, 64)
	return n
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Session) overview(ctx context.Context) (tool.Page, error) {
	text, err := s.client.Info(ctx).Result()
	if err != nil {
		return tool.Page{}, err
	}
	v := parseInfo(text)
	speed, known := s.commands.Add(number(v["total_commands_processed"]), time.Now())
	words := "measuring…"
	if known {
		words = fmt.Sprintf("%.0f a second", speed)
	}

	memory := tool.Gauge{Name: "Memory", Full: -1, Words: megabytes(number(v["used_memory"])) + ", no limit set"}
	if most := number(v["maxmemory"]); most > 0 {
		memory.Full = number(v["used_memory"]) / most
		memory.Words = megabytes(number(v["used_memory"])) + " of " + megabytes(most)
	}
	hits := "no reads yet"
	if hit, miss := number(v["keyspace_hits"]), number(v["keyspace_misses"]); hit+miss > 0 {
		hits = fmt.Sprintf("%.1f%% of reads found their key", 100*hit/(hit+miss))
	}
	clients := v["connected_clients"]
	if v["maxclients"] != "" {
		clients += " of " + v["maxclients"]
	}
	role := "primary with " + v["connected_slaves"] + " replicas"
	if v["role"] == "slave" {
		role = "replica of " + v["master_host"]
	}
	if s.cluster {
		role += ", holds one part of a cluster"
	}
	page := tool.Page{
		Gauges: []tool.Gauge{
			memory,
			{Name: "Commands", Full: -1, Words: words, Trend: slices.Clone(s.commands.Trend)},
			{Name: "Hit rate", Full: -1, Words: hits},
			{Name: "Clients", Full: -1, Words: clients},
			{Name: "Role", Full: -1, Words: role + ", running for " + (time.Duration(number(v["uptime_in_seconds"])) * time.Second).String()},
		},
		Command: "INFO", Refresh: quick,
	}
	add := func(when bool, words string) {
		if when {
			page.Problems = append(page.Problems, words)
		}
	}
	add(memory.Full >= 0.9, "memory is nearly full")
	add(number(v["evicted_keys"]) > 0, v["evicted_keys"]+" keys were removed to make room since the start")
	add(number(v["rejected_connections"]) > 0, v["rejected_connections"]+" connections were refused since the start")
	add(v["rdb_last_bgsave_status"] == "err", "the last save to disk failed")
	add(v["aof_last_write_status"] == "err", "the last write to the append-only file failed")
	add(v["role"] == "slave" && v["master_link_status"] == "down", "this replica lost its primary")

	if err := s.scan(ctx, &s.streams, "stream", false); err != nil {
		return page, nil // older than Redis 6, or not allowed: the rest is still useful
	}
	page.Grid, err = s.streamGrid(ctx)
	if err != nil {
		return tool.Page{}, err
	}
	page.Grid.Title = "TOP STREAMS"
	if !s.streams.complete {
		page.Grid.Title += " SO FAR"
	}
	page.Grid.Rows = page.Grid.Rows[:min(5, len(page.Grid.Rows))]
	page.CanOpen = true
	if len(page.Grid.Rows) == 0 {
		page.Grid = tool.Grid{}
	}
	return page, nil
}

func megabytes(n float64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", n/(1<<30))
	}
	return fmt.Sprintf("%.1f MB", n/(1<<20))
}

func (s *Session) streamsPage(ctx context.Context, fresh bool) (tool.Page, error) {
	if err := s.scan(ctx, &s.streams, "stream", fresh); err != nil {
		return tool.Page{}, err
	}
	grid, err := s.streamGrid(ctx)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{Grid: grid, CanOpen: true, Refresh: quick, Command: "SCAN 0 TYPE stream", Note: s.progress(&s.streams, "stream")}
	if s.streams.running {
		page.Refresh = scanning
	}
	if n := len(s.streams.names); n > maxStreams {
		page.Note += fmt.Sprintf(", numbers for the first %d", maxStreams)
	}
	return page, nil
}

func (s *Session) progress(k *scanner, what string) string {
	n := len(k.names)
	words := fmt.Sprintf("%d %ss", n, what)
	if n == 1 {
		words = "1 " + what
	}
	switch {
	case k.full:
		words = fmt.Sprintf("the first %d %ss, there are more", n, what)
	case !k.complete:
		words += " so far, still looking"
	}
	if s.cluster {
		words += ", on this part of the cluster"
	}
	return words
}

func (s *Session) rate(rates map[string]*tool.Rate, name string, total int64) string {
	if rates[name] == nil {
		rates[name] = &tool.Rate{}
	}
	speed, ok := rates[name].Add(float64(total), time.Now())
	if !ok {
		return tool.Null
	}
	return strconv.FormatFloat(speed, 'f', 1, 64)
}

// streamGrid shows how far behind the workers are, worst first.
func (s *Session) streamGrid(ctx context.Context) (tool.Grid, error) {
	names := slices.Clone(s.streams.names)
	slices.Sort(names)
	names = names[:min(len(names), maxStreams)]
	infos, groups := make([]*redis.XInfoStreamCmd, len(names)), make([]*redis.XInfoGroupsCmd, len(names))
	memory := make([]*redis.IntCmd, len(names))
	_, err := s.client.Pipelined(ctx, func(p redis.Pipeliner) error {
		for i, name := range names {
			infos[i], groups[i], memory[i] = p.XInfoStream(ctx, name), p.XInfoGroups(ctx, name), p.MemoryUsage(ctx, name)
		}
		return nil
	})
	if err = onlyBroken(err); err != nil {
		return tool.Grid{}, err
	}
	grid := tool.Grid{Columns: []tool.Column{{Name: "STREAM"}, {Name: "WAITING", Kind: tool.Count}, {Name: "UNFINISHED", Kind: tool.Count},
		{Name: "NEW/S", Kind: tool.Number}, {Name: "MESSAGES", Kind: tool.Count}, {Name: "GROUPS", Kind: tool.Count}, {Name: "MEMORY", Kind: tool.Bytes}}}
	for i, name := range names {
		if infos[i].Err() != nil {
			continue // deleted a moment ago
		}
		info := infos[i].Val()
		var waiting, unfinished int64
		known := s.knowsLag && len(groups[i].Val()) > 0
		for _, g := range groups[i].Val() {
			unfinished += g.Pending
			waiting = max(waiting, g.Lag)
			known = known && g.Lag >= 0
		}
		wait, speed, size := tool.Null, tool.Null, tool.Null
		if known {
			wait = whole(waiting)
		}
		if info.EntriesAdded > 0 { // Redis 7 and newer
			speed = s.rate(s.added, name, info.EntriesAdded)
		}
		if memory[i].Err() == nil {
			size = whole(memory[i].Val())
		}
		grid.Rows = append(grid.Rows, tool.Row{Key: name, Warning: waiting > 1000,
			Cells: []string{name, wait, whole(unfinished), speed, whole(info.Length), whole(info.Groups), size}})
	}
	slices.SortStableFunc(grid.Rows, func(a, b tool.Row) int {
		return cmp.Or(cmp.Compare(number(b.Cells[1]), number(a.Cells[1])), cmp.Compare(number(b.Cells[2]), number(a.Cells[2])))
	})
	return grid, nil
}

// onlyBroken ignores answers such as "no such key", which are about one command
// of many. A broken connection is about all of them.
func onlyBroken(err error) error {
	var answer redis.Error
	if errors.As(err, &answer) {
		return nil
	}
	return err
}

func (s *Session) stream(ctx context.Context, name string) (tool.Page, error) {
	messages, err := s.client.XRevRangeN(ctx, name, "+", "-", pageSize).Result()
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{Refresh: quick, Command: "XREVRANGE " + quote(name) + " + - COUNT " + fmt.Sprint(pageSize)}
	groups, err := s.client.XInfoGroups(ctx, name).Result()
	if err = onlyBroken(err); err != nil {
		return tool.Page{}, err
	}
	slices.SortFunc(groups, func(a, b redis.XInfoGroup) int {
		return cmp.Or(cmp.Compare(b.Lag, a.Lag), cmp.Compare(b.Pending, a.Pending))
	})
	if len(groups) > 0 {
		grid := tool.Grid{Title: "GROUPS", Columns: []tool.Column{{Name: "NAME"}, {Name: "WAITING", Kind: tool.Count},
			{Name: "UNFINISHED", Kind: tool.Count}, {Name: "HANDLED/S", Kind: tool.Number}, {Name: "WORKERS", Kind: tool.Count}}}
		for _, g := range groups {
			wait, speed := tool.Null, tool.Null
			if s.knowsLag && g.Lag >= 0 {
				wait = whole(g.Lag)
			}
			if g.EntriesRead > 0 {
				speed = s.rate(s.handled, name+"\x00"+g.Name, g.EntriesRead)
			}
			grid.Rows = append(grid.Rows, tool.Row{Cells: []string{g.Name, wait, whole(g.Pending), speed, whole(g.Consumers)}, Warning: g.Lag > 1000})
		}
		page.Above = append(page.Above, grid)

		// The workers of the group that is most behind.
		workers, err := s.client.XInfoConsumers(ctx, name, groups[0].Name).Result()
		if err = onlyBroken(err); err != nil {
			return tool.Page{}, err
		}
		slices.SortFunc(workers, func(a, b redis.XInfoConsumer) int { return cmp.Compare(b.Pending, a.Pending) })
		grid = tool.Grid{Title: "WORKERS IN " + groups[0].Name, Columns: []tool.Column{{Name: "NAME"}, {Name: "UNFINISHED", Kind: tool.Count}, {Name: "SILENT FOR", Kind: tool.Seconds}}}
		for _, w := range workers {
			grid.Rows = append(grid.Rows, tool.Row{Cells: []string{w.Name, whole(w.Pending), fmt.Sprintf("%.0f", w.Idle.Seconds())}, Warning: w.Pending > 0 && w.Idle > 5*time.Minute})
		}
		page.Above = append(page.Above, grid)
	}
	page.Grid = tool.Grid{Title: "LATEST MESSAGES", Columns: []tool.Column{{Name: "TIME"}, {Name: "ID"}, {Name: "MESSAGE"}}}
	for _, m := range messages {
		milliseconds, _, _ := strings.Cut(m.ID, "-")
		when := time.UnixMilli(int64(number(milliseconds))).Format("2006-01-02 15:04:05")
		var fields []string
		for _, field := range slices.Sorted(maps.Keys(m.Values)) {
			fields = append(fields, fmt.Sprintf("%s=%v", field, m.Values[field]))
		}
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{when, m.ID, strings.Join(fields, "  ")}})
	}
	return page, nil
}

// Row keys on the Keys page start with one of these.
const (
	folder = "folder "
	oneKey = "key "
)

// keysPage shows keys as folders: user:1:name is in the folder user, then 1.
func (s *Session) keysPage(ctx context.Context, r tool.Request) (tool.Page, error) {
	prefix := ""
	if len(r.Path) > 0 {
		last := r.Path[len(r.Path)-1]
		if name, ok := strings.CutPrefix(last, oneKey); ok {
			return s.value(ctx, name)
		}
		prefix = strings.TrimPrefix(last, folder)
	}
	if err := s.scan(ctx, &s.keys, "", r.Fresh); err != nil {
		return tool.Page{}, err
	}

	inside, alone, single := map[string]int{}, []string{}, map[string]string{}
	find := strings.ToLower(r.Find)
	for _, name := range s.keys.names {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		if find != "" { // a flat list of everything that matches
			if strings.Contains(strings.ToLower(name), find) {
				alone = append(alone, name)
			}
			continue
		}
		if i := strings.Index(rest, ":"); i >= 0 {
			f := prefix + rest[:i+1]
			inside[f]++
			single[f] = name
			continue
		}
		alone = append(alone, name)
	}
	var folders []string
	for f, n := range inside {
		if n == 1 {
			alone = append(alone, single[f]) // a folder for one key only costs you an Enter
		} else {
			folders = append(folders, f)
		}
	}
	slices.SortFunc(folders, func(a, b string) int { return cmp.Or(cmp.Compare(inside[b], inside[a]), cmp.Compare(a, b)) })
	slices.Sort(alone)

	all := make([]string, 0, len(folders)+len(alone))
	for _, f := range folders {
		all = append(all, folder+f)
	}
	for _, name := range alone {
		all = append(all, oneKey+name)
	}
	from := min(r.Offset, len(all))
	shown := all[from:min(len(all), from+pageSize)]
	rows, err := s.describe(ctx, shown, inside, prefix)
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Columns: []tool.Column{{Name: "NAME"}, {Name: "TYPE"}, {Name: "KEYS", Kind: tool.Count},
			{Name: "MEMORY", Kind: tool.Bytes}, {Name: "EXPIRES IN", Kind: tool.Seconds}}, Rows: rows},
		CanOpen: true, FindOnServer: true, More: from+pageSize < len(all),
		Command: "SCAN 0 MATCH " + quote(prefix+"*"), Note: s.progress(&s.keys, "key"),
	}
	if s.keys.running && !s.keys.complete {
		page.Refresh = scanning
	}
	return page, nil
}

// describe asks for the type, size and expiry, only of the keys on this page.
func (s *Session) describe(ctx context.Context, keys []string, inside map[string]int, prefix string) ([]tool.Row, error) {
	kinds, expiry, memory := map[string]*redis.StatusCmd{}, map[string]*redis.DurationCmd{}, map[string]*redis.IntCmd{}
	_, err := s.client.Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, k := range keys {
			if name, ok := strings.CutPrefix(k, oneKey); ok {
				kinds[k], expiry[k], memory[k] = p.Type(ctx, name), p.PTTL(ctx, name), p.MemoryUsage(ctx, name)
			}
		}
		return nil
	})
	if err = onlyBroken(err); err != nil {
		return nil, err
	}
	rows := make([]tool.Row, 0, len(keys))
	for _, k := range keys {
		if f, ok := strings.CutPrefix(k, folder); ok {
			short := strings.TrimPrefix(f, prefix)
			rows = append(rows, tool.Row{Key: k, Name: short, Cells: []string{short, "folder", strconv.Itoa(inside[f]), tool.Null, tool.Null}})
			continue
		}
		name := strings.TrimPrefix(k, oneKey)
		size, ends := tool.Null, tool.Null
		if memory[k].Err() == nil {
			size = whole(memory[k].Val())
		}
		if left := expiry[k].Val(); left > 0 {
			ends = fmt.Sprintf("%.0f", left.Seconds())
		}
		kind := kinds[k].Val()
		if kind == "none" {
			kind = "gone" // it expired after we found it
		}
		short := strings.TrimPrefix(name, prefix)
		rows = append(rows, tool.Row{Key: k, Name: short, Cells: []string{short, kind, tool.Null, size, ends}})
	}
	return rows, nil
}

// value shows one key. Every type gets the view that fits it.
func (s *Session) value(ctx context.Context, name string) (tool.Page, error) {
	kind, err := s.client.Type(ctx, name).Result()
	if err != nil {
		return tool.Page{}, err
	}
	var page tool.Page
	var size int64
	unit := "items"
	switch kind {
	case "none":
		return tool.Page{Text: "This key no longer exists."}, nil
	case "stream":
		return s.stream(ctx, name)
	case "string":
		unit = "bytes"
		page.Command = "GET " + quote(name)
		if size, err = s.client.StrLen(ctx, name).Result(); err == nil {
			page.Text, err = s.client.GetRange(ctx, name, 0, textLimit-1).Result()
			page.Text = pretty(page.Text)
			if page.Text == "" {
				page.Text = "(empty text)"
			}
		}
	case "hash":
		unit = "fields"
		page.Command = "HSCAN " + quote(name) + " 0"
		page.Grid.Columns = []tool.Column{{Name: "FIELD"}, {Name: "VALUE"}}
		if size, err = s.client.HLen(ctx, name).Result(); err == nil {
			var fields []string
			fields, _, err = s.client.HScan(ctx, name, 0, "", 2*pageSize).Result()
			for i := 0; i+1 < len(fields); i += 2 {
				page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: fields[i : i+2]})
			}
		}
	case "list":
		page.Command = fmt.Sprintf("LRANGE %s 0 %d", quote(name), 2*pageSize-1)
		page.Grid.Columns = []tool.Column{{Name: "#", Kind: tool.Number}, {Name: "VALUE"}}
		if size, err = s.client.LLen(ctx, name).Result(); err == nil {
			var items []string
			items, err = s.client.LRange(ctx, name, 0, 2*pageSize-1).Result()
			for i, item := range items {
				page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{strconv.Itoa(i), item}})
			}
		}
	case "set":
		page.Command = "SSCAN " + quote(name) + " 0"
		page.Grid.Columns = []tool.Column{{Name: "VALUE"}}
		if size, err = s.client.SCard(ctx, name).Result(); err == nil {
			var items []string
			items, _, err = s.client.SScan(ctx, name, 0, "", 2*pageSize).Result()
			for _, item := range items {
				page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{item}})
			}
		}
	case "zset":
		page.Command = fmt.Sprintf("ZREVRANGE %s 0 %d WITHSCORES", quote(name), 2*pageSize-1)
		page.Grid.Columns = []tool.Column{{Name: "SCORE", Kind: tool.Number}, {Name: "VALUE"}}
		if size, err = s.client.ZCard(ctx, name).Result(); err == nil {
			var items []redis.Z
			items, err = s.client.ZRevRangeWithScores(ctx, name, 0, 2*pageSize-1).Result()
			for _, z := range items {
				page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{strconv.FormatFloat(z.Score, 'f', -1, 64), fmt.Sprint(z.Member)}})
			}
		}
	case "ReJSON-RL":
		page.Command = "JSON.GET " + quote(name)
		page.Text, err = s.client.Do(ctx, "JSON.GET", name).Text()
		size, unit = int64(len(page.Text)), "bytes"
		page.Text = pretty(page.Text[:min(len(page.Text), textLimit)])
	default:
		return tool.Page{Text: "uhoh can't show the type " + kind + " yet."}, nil
	}
	if err != nil {
		return tool.Page{}, err
	}
	page.Note = fmt.Sprintf("%s, %d %s", kind, size, unit)
	switch n := int64(len(page.Grid.Rows)); {
	case n > 0 && n < size:
		page.Note = fmt.Sprintf("%s, showing %d of %d %s", kind, n, size, unit)
	case unit == "bytes" && size > textLimit:
		page.Note += fmt.Sprintf(", showing the first %d", textLimit)
	}
	if left, err := s.client.PTTL(ctx, name).Result(); err == nil && left > 0 {
		page.Note += ", expires in " + left.Round(time.Second).String()
	}
	return page, nil
}

// pretty spreads JSON over several lines.
func pretty(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return text
	}
	var out bytes.Buffer
	if json.Indent(&out, []byte(trimmed), "", "  ") != nil {
		return text
	}
	return out.String()
}

// quote writes a name the way redis-cli wants it.
func quote(name string) string {
	if name != "" && !strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r == '"' || r == '\'' || r == '\\' || r > '~' }) {
		return name
	}
	return strconv.Quote(name)
}

func (s *Session) databases(ctx context.Context) (tool.Page, error) {
	info, err := s.client.Info(ctx, "keyspace").Result()
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid:    tool.Grid{Columns: []tool.Column{{Name: "DATABASE", Kind: tool.Number}, {Name: "KEYS", Kind: tool.Count}, {Name: "WITH EXPIRY", Kind: tool.Count}}},
		CanOpen: true, OpensDatabase: true, Command: "INFO keyspace", Refresh: 5 * quick,
		Note: fmt.Sprintf("you are in database %d, empty ones are not listed", s.database),
	}
	values := parseInfo(info)
	for i := range 1000 { // in order, and INFO only lists databases with keys
		value, ok := values["db"+strconv.Itoa(i)]
		if !ok {
			continue
		}
		counts := map[string]string{}
		for _, part := range strings.Split(value, ",") {
			name, count, _ := strings.Cut(part, "=")
			counts[name] = count
		}
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Key: strconv.Itoa(i), Cells: []string{strconv.Itoa(i), counts["keys"], counts["expires"]}})
	}
	return page, nil
}

func (s *Session) slowLog(ctx context.Context) (tool.Page, error) {
	entries, err := s.client.SlowLogGet(ctx, 128).Result()
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid:    tool.Grid{Columns: []tool.Column{{Name: "TIME"}, {Name: "MILLISECONDS", Kind: tool.Number}, {Name: "COMMAND"}, {Name: "FROM"}, {Name: "CLIENT"}}},
		Command: "SLOWLOG GET 128", Refresh: 5 * quick, Note: "the slowest recent commands. While one runs, all others wait.",
	}
	for _, e := range entries {
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{e.Time.Format("2006-01-02 15:04:05"),
			fmt.Sprintf("%.1f", float64(e.Duration.Microseconds())/1000), strings.Join(e.Args, " "), e.ClientAddr, e.ClientName}})
	}
	return page, nil
}

func (s *Session) clients(ctx context.Context) (tool.Page, error) {
	list, err := s.client.ClientList(ctx).Result()
	if err != nil {
		return tool.Page{}, err
	}
	page := tool.Page{
		Grid: tool.Grid{Columns: []tool.Column{{Name: "FROM"}, {Name: "NAME"}, {Name: "USER"}, {Name: "DB", Kind: tool.Number}, {Name: "LAST COMMAND"},
			{Name: "QUIET FOR", Kind: tool.Seconds}, {Name: "CONNECTED", Kind: tool.Seconds}, {Name: "MEMORY", Kind: tool.Bytes}}},
		Command: "CLIENT LIST", Refresh: 2 * quick,
	}
	for line := range strings.Lines(list) {
		v := map[string]string{}
		for _, field := range strings.Fields(line) {
			name, value, _ := strings.Cut(field, "=")
			v[name] = value
		}
		if v["name"] == "uhoh" {
			continue // that's us
		}
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Cells: []string{v["addr"], v["name"], v["user"], v["db"], v["cmd"], v["idle"], v["age"], cmp.Or(v["tot-mem"], tool.Null)}})
	}
	page.Note = fmt.Sprintf("%d clients", len(page.Grid.Rows))
	return page, nil
}
