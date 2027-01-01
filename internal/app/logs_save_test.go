package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
)

// savedIn returns the only file in a folder.
func savedIn(t *testing.T, folder string) (path, content string) {
	t.Helper()
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 1 {
		t.Fatalf("want one file, got %v %v", files, err)
	}
	path = filepath.Join(folder, files[0].Name())
	all, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, string(all)
}

func TestSaveAllLines(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	m, _, s := openLogScreen(t, WorkspaceLayout, 160, 24)
	m = pressDesk(m, "S")
	want(t, m, "no lines to save")
	s.write(0, 300, `{"msg":"line %d"}`)
	m = pressDesk(tick(m), "S")
	want(t, m, "save all 300 lines to ", "worker-app-20", ".log▏", "enter save")
	m = pressDesk(m, "enter")
	want(t, m, "✓ done: saved 300 lines to ")
	path, content := savedIn(t, folder)
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) != 300 || !strings.HasSuffix(lines[299], ` {"msg":"line 299"}`) {
		t.Errorf("%d lines, the last is %q", len(lines), lines[len(lines)-1])
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.Fields(lines[0])[0]); err != nil {
		t.Error(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v", info.Mode())
	}
}

func TestSaveOnlyWhatYouSee(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	m, _, s := openLogScreen(t, WorkspaceLayout, 160, 24)
	shopLog(s)
	m = pressDesk(tick(m), "s", "enter", "S")
	want(t, m, "save only the 10 matching lines to ")
	pressDesk(m, "enter")
	if _, content := savedIn(t, folder); strings.Count(content, "failed") != 10 || strings.Count(content, "\n") != 10 {
		t.Errorf("saved:\n%s", content)
	}
}

func TestSaveNeverOverwrites(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "mine.txt")
	if err := os.WriteFile(path, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, s := openLogScreen(t, WorkspaceLayout, 160, 24)
	s.write(0, 5, "line %d")
	m = pressDesk(tick(m), "S")
	m.logs.save.path.text = path
	m = pressDesk(m, "enter")
	want(t, m, "already there: choose another name", "save all 5 lines")
	if _, err := writeLog(path, m.logs.store, 0, 5, nil); err == nil {
		t.Error("it came in between, and was overwritten")
	}
	if _, content := savedIn(t, folder); content != "precious" {
		t.Errorf("now it is %q", content)
	}

	m.logs.save.path.text = filepath.Join(folder, "no", "such", "folder.log")
	m = pressDesk(m, "enter")
	want(t, m, "could not save", "save all 5 lines") // you can type another one
	next, _ := m.Update(tea.PasteMsg{Content: "x\n"})
	if got := next.(Model).logs.save.path.text; !strings.HasSuffix(got, "folder.logx") {
		t.Errorf("pasted: %q", got)
	}
	if m = pressDesk(m, "q", "esc"); m.logs == nil || m.logs.save.asking {
		t.Error("esc only closes the question")
	}
}

func TestLinesStayWhileSaving(t *testing.T) {
	m, _, s := openLogScreen(t, WorkspaceLayout, 160, 24)
	s.write(0, 5, "line %d")
	m = tick(m)
	m.logs.save.running = true
	for _, key := range []string{"esc", "x", "p", "q"} {
		if m = pressDesk(m, key); m.logs == nil || s.ctx.Err() != nil {
			t.Fatalf("%s ended the log", key)
		}
		want(t, m, "still saving")
	}
}

func TestWriteRows(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	store, err := logstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i := range 3 * alikeStep {
		store.Add(logstore.Line{Text: "web" + podMark + strings.Repeat("i", i%7)})
	}
	var b strings.Builder
	rows := []int{1, 2, gap, 5, gap, alikeStep + 3, 2*alikeStep + 1}
	err = writeRows(store, rows, func(l logstore.Line) { b.WriteString(l.Text[4:] + ",") }, func() { b.WriteString("--,") })
	want := "i,ii,--,iiiii,--," + strings.Repeat("i", (alikeStep+3)%7) + "," + strings.Repeat("i", (2*alikeStep+1)%7) + ","
	if err != nil || b.String() != want {
		t.Errorf("got %s %v, want %s", b.String(), err, want)
	}
	if _, err := writeLog(filepath.Join(t.TempDir(), "a"), store, 0, 9, []int{}); err == nil {
		t.Error("no rows must not mean all lines")
	}
}

func TestShortPath(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	for full, short := range map[string]string{"/home/me/a.log": "~/a.log", "/home/meadow/a.log": "/home/meadow/a.log", "a.log": "a.log"} {
		if got := shortPath(full); got != short || fullPath(got) != full {
			t.Errorf("%s became %s and then %s", full, got, fullPath(got))
		}
	}
}
