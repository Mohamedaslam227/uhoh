package redis

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// whole1 loads a page until every key was measured.
func whole1(t *testing.T, load func(tool.Request) tool.Page, tab string, fresh bool) tool.Page {
	t.Helper()
	page := load(tool.Request{Tab: tab, Fresh: fresh})
	for i := 0; page.Refresh == scanning; i++ {
		if i == 200 {
			t.Fatalf("never done: %s", page.Note)
		}
		page = load(tool.Request{Tab: tab})
	}
	return page
}

func TestBiggestKeys(t *testing.T) {
	admin, dial := startServer(t)
	ctx := t.Context()
	pipe := admin.Pipeline()
	for i := range 1000 {
		pipe.Set(ctx, fmt.Sprintf("small:%d", i), "x", 0)
	}
	pipe.Set(ctx, "huge", strings.Repeat("x", 900_000), time.Hour)
	pipe.RPush(ctx, "list", strings.Repeat("y", 200_000), "z")
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	_, load := open1(t, dial, tool.Login{})
	page := whole1(t, load, "Biggest keys", false)
	first, second := page.Grid.Rows[0], page.Grid.Rows[1]
	if first.Cells[0] != "huge" || first.Cells[1] != "string" || number(first.Cells[2]) < 900_000 || number(first.Cells[4]) < 3000 {
		t.Errorf("first: %q", first.Cells)
	}
	if second.Cells[0] != "list" || second.Cells[4] != tool.Null {
		t.Errorf("second: %q", second.Cells)
	}
	if len(page.Grid.Rows) != mostShown || !strings.HasPrefix(page.Note, "1002 keys, 1.") || !strings.Contains(page.Note, "the biggest 200 are shown") {
		t.Errorf("%d rows, %s", len(page.Grid.Rows), page.Note)
	}
	if value := load(tool.Request{Tab: "Biggest keys", Path: []string{second.Key}}); !strings.HasPrefix(value.Note, "list, 2 items") {
		t.Errorf("open: %s", value.Note)
	}

	// Only asking again finds what is new.
	admin.Set(ctx, "new", strings.Repeat("x", 2_000_000), 0)
	admin.Del(ctx, "list")
	page = whole1(t, load, "Biggest keys", true)
	if page.Grid.Rows[0].Cells[0] != "new" || page.Grid.Rows[2].Cells[0] == "list" {
		t.Errorf("after a refresh: %q", page.Grid.Rows[0].Cells)
	}
}

func TestBiggestKeysInSteps(t *testing.T) {
	admin, dial := startServer(t, "--enable-debug-command", "yes")
	if err := admin.Do(t.Context(), "DEBUG", "POPULATE", 150_000, "item", 10).Err(); err != nil {
		t.Skip(err)
	}
	_, load := open1(t, dial, tool.Login{})
	start := time.Now()
	page := load(tool.Request{Tab: "Biggest keys"})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the first page took %v", took)
	}
	if page.Refresh != scanning || !strings.Contains(page.Note, "so far") && !strings.Contains(page.Note, "SO FAR") {
		t.Errorf("it does not say that it is not done: %q", page.Note)
	}
	if page = whole1(t, load, "Biggest keys", false); !strings.HasPrefix(page.Note, "150000 keys") {
		t.Error(page.Note)
	}
}

func TestBiggestKeysNeedPermission(t *testing.T) {
	admin, dial := startServer(t)
	admin.Set(t.Context(), "a", 1, 0)
	if err := admin.Do(t.Context(), "ACL", "SETUSER", "limited", "on", ">pw", "~*", "+@all", "-memory").Err(); err != nil {
		t.Skip(err)
	}
	s, _ := open1(t, dial, tool.Login{User: "limited", Password: "pw"})
	if _, err := s.Load(t.Context(), tool.Request{Tab: "Biggest keys"}); err == nil || !strings.Contains(err.Error(), "no permission") {
		t.Errorf("got %v", err)
	}
}

func TestNeverExpire(t *testing.T) {
	admin, dial := startServer(t)
	ctx := t.Context()
	_, load := open1(t, dial, tool.Login{})
	if page := whole1(t, load, "Never expire", false); page.Text != "This database has no keys." {
		t.Errorf("empty: %+v", page)
	}
	admin.Set(ctx, "cart:1", "x", time.Hour)
	if page := whole1(t, load, "Never expire", true); page.Text != "Every key has an expiry." {
		t.Errorf("all expire: %+v", page)
	}
	admin.Set(ctx, "session:1", strings.Repeat("x", 5000), 0)
	admin.Set(ctx, "session:2", "x", 0)
	admin.Set(ctx, "alone", strings.Repeat("x", 90_000), 0)
	page := whole1(t, load, "Never expire", true)
	if len(page.Grid.Rows) != 3 || page.Grid.Rows[0].Cells[0] != "alone" || page.Grid.Rows[2].Cells[0] != "session:2" {
		t.Errorf("keys: %s", cells(page))
	}
	if folders := page.Above[0].Rows; len(folders) != 2 || folders[0].Cells[0] != "(no folder)" || strings.Join(folders[1].Cells[:2], " ") != "session: 2" {
		t.Errorf("folders: %+v", folders)
	}
	if !strings.HasPrefix(page.Note, "75% of all keys never expire: 3 keys, 0.1 MB") {
		t.Error(page.Note)
	}
	for i := range 9 {
		admin.Set(ctx, fmt.Sprintf("f%d:x", i), "x", 0)
	}
	page = whole1(t, load, "Never expire", true)
	if len(page.Above[0].Rows) != 5 || !strings.Contains(page.Above[0].Title, "5 BIGGEST OF 11 FOLDERS") {
		t.Errorf("many folders: %+v", page.Above[0])
	}
}
