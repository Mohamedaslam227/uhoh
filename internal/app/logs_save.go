package app

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
)

// logSave is the question where to save the log.
type logSave struct {
	asking  bool
	path    textInput
	running bool // the lines must stay until they are all written
}

type logSaved struct {
	seq   int
	lines int
	path  string
	err   error
}

// askSave asks for a file name, and suggests one in the folder you started uhoh in.
func (m *Model) askSave() {
	v := m.logs
	switch {
	case v.save.running:
		m.notice = "still saving, one moment"
		return
	case v.next == v.first:
		m.notice = "there are no lines to save yet"
		return
	case v.onlyMatches && v.next-v.searched > findStep:
		m.notice = "still searching, try again in a moment"
		return
	case v.onlyMatches && len(v.matches) == 0:
		m.notice = "no line matches, so there is nothing to save"
		return
	}
	name := v.pod
	if !v.isApp() && len(v.containers) > 1 {
		name += "-" + v.containers[v.container]
	}
	name += time.Now().Format("-20060102-150405") + ".log"
	v.save = logSave{asking: true, path: textInput{suggestPath(name)}}
}

// suggestPath is in the folder you started uhoh in.
func suggestPath(name string) string {
	folder, err := os.Getwd()
	if err != nil {
		folder = os.TempDir()
	}
	return shortPath(filepath.Join(folder, name))
}

func (m *Model) handleSaveKey(msg tea.KeyPressMsg) tea.Cmd {
	s := &m.logs.save
	switch msg.String() {
	case "esc":
		s.asking = false
	case "enter":
		return m.saveLog()
	default:
		s.path.key(msg)
	}
	return nil
}

func (m *Model) saveLog() tea.Cmd {
	v := m.logs
	path := fullPath(strings.TrimSpace(v.save.path.text))
	if path == "" {
		m.notice = "type a file name first"
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		m.notice = "this file is already there: choose another name"
		return nil
	}
	v.save.asking, v.save.running = false, true

	// Only what is there now. New lines keep coming.
	store, first, next := v.store, v.first, v.next
	var rows []int
	if v.onlyMatches {
		rows = append([]int{}, v.rowsOf(v.matches)...) // never nil, which means all lines
	}
	msg := logSaved{seq: v.seq, path: path}
	return func() tea.Msg {
		msg.lines, msg.err = writeLog(path, store, first, next, rows)
		return msg
	}
}

// savedLog says how it went.
func (m *Model) savedLog(msg logSaved) {
	if msg.seq != m.logs.seq {
		return
	}
	s := &m.logs.save
	s.running = false
	if msg.err != nil {
		m.notice = "could not save: " + oneLine(msg.err.Error())
		s.asking = true // so you can try another place
		return
	}
	m.notice = "done: saved " + countOf(msg.lines, "line") + " to " + shortPath(msg.path)
}

// writeLog writes lines to a new file: the ones in rows, or all with nil. The file
// gets its name at the end, so you never find half a log under it.
func writeLog(path string, store *logstore.Store, first, next int, rows []int) (lines int, err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".uhoh-*.part") // only this user can read it
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()

	w := bufio.NewWriterSize(file, 256<<10)
	write := func(line logstore.Line) {
		pod, text := splitPod(line.Text)
		if pod != "" {
			pod = "[" + pod + "] "
		}
		fmt.Fprintf(w, "%s %s%s\n", line.Time.UTC().Format(time.RFC3339Nano), pod, text)
		lines++
	}
	if rows == nil {
		err = writeAll(store, first, next, write)
	} else {
		err = writeRows(store, rows, write, func() { fmt.Fprintln(w, "--") }) // as grep does
	}
	if err == nil {
		err = w.Flush() // this also gives the error of an earlier write
	}
	if err != nil {
		return 0, err
	}
	if lines == 0 {
		return 0, errors.New("these lines are not there any more")
	}
	if err = file.Close(); err != nil {
		return 0, err
	}
	if _, err = os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			err = errors.New("this file is already there")
		}
		return 0, err
	}
	err = os.Rename(file.Name(), path)
	return lines, err
}

func writeAll(store *logstore.Store, from, to int, write func(logstore.Line)) error {
	for from < to {
		lines, first, err := store.Read(from, min(alikeStep, to-from))
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return nil
		}
		for _, line := range lines {
			write(line)
		}
		from = first + len(lines)
	}
	return nil
}

// writeRows reads the log from top to bottom, and skips what you don't want.
func writeRows(store *logstore.Store, rows []int, write func(logstore.Line), between func()) error {
	wrote, newGroup := false, false
	for i := 0; i < len(rows); {
		if rows[i] == gap {
			newGroup = wrote
			i++
			continue
		}
		// Lines that are close together are read in one go.
		n := 1
		for j := i + 1; j < len(rows) && (rows[j] == gap || rows[j] < rows[i]+alikeStep); j++ {
			if rows[j] != gap {
				n = rows[j] - rows[i] + 1
			}
		}
		lines, first, err := store.Read(rows[i], n)
		if err != nil {
			return err
		}
		for end := rows[i] + n; i < len(rows) && rows[i] < end; i++ {
			at := rows[i] - first
			switch {
			case rows[i] == gap:
				newGroup = wrote
			case at >= 0 && at < len(lines): // the oldest ones can be dropped by now
				if newGroup {
					between()
				}
				write(lines[at])
				wrote, newGroup = true, false
			}
		}
	}
	return nil
}

// saveInfo is the question on screen.
func (m Model) saveInfo() string {
	v := m.logs
	what := "save all " + countOf(v.next-v.first, "line")
	if v.onlyMatches {
		what = "save only the " + countOf(len(v.matches), "matching line")
		if v.around > 0 {
			what += " and the lines around"
		}
	}
	return m.pathQuestion(what+" to ", v.save.path.text, m.width)
}

// pathQuestion shows a path you are typing. Its end matters most.
func (m Model) pathQuestion(what, path string, width int) string {
	room := max(10, width-4-ansi.StringWidth(what))
	path += "▏"
	if over := ansi.StringWidth(path) - room; over > 0 {
		path = ansi.TruncateLeft(path, over+1, "…")
	}
	return "  " + m.theme.strong.Render(what) + m.theme.key.Render(path)
}

func countOf(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return thousands(int64(n)) + " " + word
}

// shortPath writes your home folder as ~.
func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// fullPath is the other way round.
func fullPath(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"+string(filepath.Separator)); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}
