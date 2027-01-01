package redis

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

const (
	measureStep = 250 // keys in one round trip
	mostShown   = 200

	foldersShown = 5
)

// keySize is what we know about one key.
type keySize struct {
	name   string
	memory int64
	left   time.Duration // until it expires, or forever
}

const forever = time.Duration(-1) // this is what Redis answers

// measurer asks for the size of every key we found, a little at a time.
type measurer struct {
	of    time.Time // which scan the names are from
	names []string
	done  int // how many names were asked
	sizes []keySize
}

func (k *measurer) complete() bool { return k.done >= len(k.names) }

// measure continues for a short time. Call it again until it is complete.
func (s *Session) measure(ctx context.Context, fresh bool) error {
	if err := s.scan(ctx, &s.keys, "", fresh); err != nil {
		return err
	}
	k := &s.sizes
	if s.keys.running && k.of.IsZero() {
		return nil // wait for the whole list, or the biggest key could be missing
	}
	if !k.of.Equal(s.keys.finished) {
		*k = measurer{of: s.keys.finished, names: slices.Clone(s.keys.names)}
	}
	for start := time.Now(); !k.complete() && time.Since(start) < scanBudget; {
		names := k.names[k.done:min(len(k.names), k.done+measureStep)]
		memory, left := make([]*redis.IntCmd, len(names)), make([]*redis.DurationCmd, len(names))
		_, err := s.client.Pipelined(ctx, func(p redis.Pipeliner) error {
			for i, name := range names {
				memory[i], left[i] = p.MemoryUsage(ctx, name), p.PTTL(ctx, name)
			}
			return nil
		})
		if err = onlyBroken(err); err != nil {
			return err
		}
		for i, name := range names {
			if err := memory[i].Err(); err != nil && !errors.Is(err, redis.Nil) {
				return err // not allowed, or older than Redis 4. Without sizes this page makes no sense.
			}
			if memory[i].Err() == nil && left[i].Err() == nil && left[i].Val() != -2 { // -2: it is gone
				k.sizes = append(k.sizes, keySize{name, memory[i].Val(), left[i].Val()})
			}
		}
		k.done += len(names)
	}
	return nil
}

func (s *Session) biggestKeys(ctx context.Context, fresh bool) (tool.Page, error) {
	if err := s.measure(ctx, fresh); err != nil {
		return tool.Page{}, err
	}
	all := slices.Clone(s.sizes.sizes)
	total := int64(0)
	for _, k := range all {
		total += k.memory
	}
	page, err := s.sizePage(ctx, all, total)
	return page, err
}

// sizePage shows the biggest of some keys. The sizes of the others count in total.
func (s *Session) sizePage(ctx context.Context, keys []keySize, total int64) (tool.Page, error) {
	page := tool.Page{CanOpen: true, Grid: tool.Grid{Columns: []tool.Column{{Name: "KEY"}, {Name: "TYPE"}, {Name: "MEMORY", Kind: tool.Bytes},
		{Name: "% OF ALL", Kind: tool.Number}, {Name: "EXPIRES IN", Kind: tool.Seconds}}}}
	slices.SortFunc(keys, func(a, b keySize) int { return cmp.Or(cmp.Compare(b.memory, a.memory), cmp.Compare(a.name, b.name)) })
	shown := keys[:min(len(keys), mostShown)]
	kinds := make([]*redis.StatusCmd, len(shown))
	_, err := s.client.Pipelined(ctx, func(p redis.Pipeliner) error {
		for i, k := range shown {
			kinds[i] = p.Type(ctx, k.name)
		}
		return nil
	})
	if err = onlyBroken(err); err != nil {
		return tool.Page{}, err
	}
	for i, k := range shown {
		ends, kind := tool.Null, kinds[i].Val()
		if k.left >= 0 {
			ends = fmt.Sprintf("%.0f", k.left.Seconds())
		}
		if kind == "none" {
			kind = "gone"
		}
		share := fmt.Sprintf("%.1f", 100*float64(k.memory)/float64(max(1, total)))
		page.Grid.Rows = append(page.Grid.Rows, tool.Row{Key: oneKey + k.name, Name: k.name, Cells: []string{k.name, kind, whole(k.memory), share, ends}})
	}
	page.Command = "MEMORY USAGE key"
	if len(shown) > 0 {
		page.Command = "MEMORY USAGE " + quote(shown[0].name)
	}
	page.Note = s.measured(len(keys), total)
	if s.keys.running || !s.sizes.complete() {
		page.Refresh = scanning
	}
	return page, nil
}

// measured says how much of the server this page is about.
func (s *Session) measured(keys int, total int64) string {
	k := &s.sizes
	if k.of.IsZero() {
		return fmt.Sprintf("looking for keys, %d so far…", len(s.keys.names))
	}
	var parts []string
	if !k.complete() {
		parts = append(parts, fmt.Sprintf("SO FAR, %d of %d keys measured", k.done, len(k.names)))
	}
	parts = append(parts, strings.TrimSpace(fmt.Sprintf("%d keys, %s", keys, megabytes(float64(total)))))
	if keys > mostShown {
		parts = append(parts, fmt.Sprintf("the biggest %d are shown", mostShown))
	}
	if s.keys.full {
		parts = append(parts, fmt.Sprintf("there are more than %d keys, the others were not measured", maxNames))
	}
	if s.cluster {
		parts = append(parts, "on this part of the cluster")
	}
	return strings.Join(append(parts, "r measures again"), ", ")
}

// neverExpire lists the keys that stay until somebody deletes them. A forgotten
// expiry is the usual reason why Redis slowly fills up.
func (s *Session) neverExpire(ctx context.Context, fresh bool) (tool.Page, error) {
	if err := s.measure(ctx, fresh); err != nil {
		return tool.Page{}, err
	}
	type group struct {
		keys, memory int64
	}
	var stay []keySize
	groups, total := map[string]group{}, int64(0)
	for _, k := range s.sizes.sizes {
		if k.left != forever {
			continue
		}
		stay = append(stay, k)
		total += k.memory
		name, _, inside := strings.Cut(k.name, ":")
		if inside {
			name += ":"
		} else {
			name = "(no folder)"
		}
		g := groups[name]
		groups[name] = group{g.keys + 1, g.memory + k.memory}
	}
	known := len(s.sizes.sizes)
	page, err := s.sizePage(ctx, stay, total)
	if err != nil {
		return tool.Page{}, err
	}
	// The expiry is the same for all of these, so the column says nothing.
	last := len(page.Grid.Columns) - 1
	page.Grid.Columns = page.Grid.Columns[:last]
	page.Grid.Columns[last-1].Name = "% OF THESE"
	for i := range page.Grid.Rows {
		page.Grid.Rows[i].Cells = page.Grid.Rows[i].Cells[:last]
	}
	switch {
	case s.sizes.of.IsZero() || !s.sizes.complete():
	case len(stay) == 0:
		page.Text = "Every key has an expiry."
		if known == 0 {
			page.Text = "This database has no keys."
		}
		return page, nil
	default:
		page.Note = fmt.Sprintf("%.0f%% of all keys never expire: ", 100*float64(len(stay))/float64(known)) + page.Note
	}
	if len(groups) > 1 {
		page.Grid.Title = "BIGGEST KEYS WITHOUT AN EXPIRY"
		above := tool.Grid{Title: "WHERE THEY ARE", Columns: []tool.Column{{Name: "FOLDER"}, {Name: "KEYS", Kind: tool.Count}, {Name: "MEMORY", Kind: tool.Bytes}}}
		names := slices.SortedFunc(maps.Keys(groups), func(a, b string) int {
			return cmp.Or(cmp.Compare(groups[b].memory, groups[a].memory), cmp.Compare(a, b))
		})
		for _, name := range names[:min(len(names), foldersShown)] {
			above.Rows = append(above.Rows, tool.Row{Cells: []string{name, whole(groups[name].keys), whole(groups[name].memory)}})
		}
		if len(names) > foldersShown {
			above.Title = fmt.Sprintf("WHERE THEY ARE, THE %d BIGGEST OF %d FOLDERS", foldersShown, len(names))
		}
		page.Above = append(page.Above, above)
	}
	return page, nil
}
