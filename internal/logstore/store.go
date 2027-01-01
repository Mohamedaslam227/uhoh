// Package logstore keeps log lines in temporary files, so a fast log can be
// searched without filling the memory.
package logstore

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	defaultLimit = 1 << 30  // 1 GB in total
	defaultPiece = 64 << 20 // in pieces of 64 MB, so dropping old lines is one delete
	indexEvery   = 100      // we remember where every 100th line starts
	minFreeDisk  = 2 << 30  // below this, we drop old lines early
)

// Line is one log line and when it was written.
type Line struct {
	Time time.Time
	Text string
}

// Store keeps the newest lines. Lines are numbered from 0 and keep their number
// when older ones are dropped.
//
// One goroutine adds lines while the screen reads them, so every method takes
// the lock first. Many readers may hold it together, but a writer holds it alone.
type Store struct {
	mu        sync.RWMutex
	dir       string
	pieces    []*piece
	limit     int64
	pieceSize int64
	freeDisk  func(dir string) (int64, error)
	closed    bool
}

// piece is one file.
type piece struct {
	file  *os.File
	first int     // the number of its first line
	lines int     // how many it has
	size  int64   // in bytes
	index []int64 // where lines first, first+100, first+200... start
}

// Open makes an empty store in the user's cache folder.
func Open() (*Store, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("find the cache folder: %w", err)
	}
	return open(filepath.Join(cache, "uhoh"), defaultLimit, defaultPiece)
}

func open(dir string, limit, pieceSize int64) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the log folder: %w", err)
	}
	s := &Store{dir: dir, limit: limit, pieceSize: pieceSize, freeDisk: freeDisk}
	if err := s.addPiece(0); err != nil {
		return nil, err
	}
	return s, nil
}

// addPiece starts a new file. The file is deleted at once, while we keep it open:
// on Linux and Mac it stays usable until we close it. So nothing can be left
// behind, even after a crash.
func (s *Store) addPiece(first int) error {
	file, err := os.CreateTemp(s.dir, "log-*") // only this user can read it
	if err != nil {
		return fmt.Errorf("make a log file: %w", err)
	}
	if err := os.Remove(file.Name()); err != nil {
		file.Close()
		return fmt.Errorf("hide the log file: %w", err)
	}
	s.pieces = append(s.pieces, &piece{file: file, first: first})
	return nil
}

// Add saves one line. The text must not contain a line break.
func (s *Store) Add(line Line) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("the log is closed")
	}

	last := s.pieces[len(s.pieces)-1]
	if last.size >= s.pieceSize {
		if err := s.addPiece(last.first + last.lines); err != nil {
			return err
		}
		last = s.pieces[len(s.pieces)-1]
		s.makeRoom()
	}

	record := line.Time.UTC().Format(time.RFC3339Nano) + " " + line.Text + "\n"
	n, err := last.file.WriteAt([]byte(record), last.size)
	if err != nil {
		// Probably a full disk. A half-written line is overwritten by the next one.
		s.dropOldest()
		return fmt.Errorf("save a log line (%d of %d bytes): %w", n, len(record), err)
	}
	if last.lines%indexEvery == 0 {
		last.index = append(last.index, last.size)
	}
	last.lines++
	last.size += int64(n)
	return nil
}

// makeRoom drops the oldest pieces when there are too many, or the disk is
// nearly full.
func (s *Store) makeRoom() {
	most := max(2, int(s.limit/s.pieceSize))
	if free, err := s.freeDisk(s.dir); err == nil && free < minFreeDisk {
		most = 2
	}
	for len(s.pieces) > most {
		s.dropOldest()
	}
}

func (s *Store) dropOldest() {
	if len(s.pieces) < 2 {
		return // never drop the piece we are writing to
	}
	s.pieces[0].file.Close() // this also frees the disk space
	s.pieces[0] = nil
	s.pieces = s.pieces[1:]
}

func freeDisk(dir string) (int64, error) {
	var disk unix.Statfs_t
	if err := unix.Statfs(dir, &disk); err != nil {
		return 0, err
	}
	return int64(disk.Bavail) * int64(disk.Bsize), nil
}

// Bounds returns the number of the oldest line we have, and of the next new one.
func (s *Store) Bounds() (first, next int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bounds()
}

func (s *Store) bounds() (first, next int) {
	if s.closed {
		return 0, 0
	}
	last := s.pieces[len(s.pieces)-1]
	return s.pieces[0].first, last.first + last.lines
}

// Lines returns up to n lines, starting at a line number.
func (s *Store) Lines(from, n int) ([]Line, error) {
	lines, _, err := s.Read(from, n)
	return lines, err
}

// Read is like Lines, and also says which line is the first one. That is a later
// one than you asked for when the oldest lines were dropped.
func (s *Store) Read(from, n int) (lines []Line, first int, err error) {
	lines = make([]Line, 0, n)
	err = s.each(from, n, func(number int, record []byte) {
		if len(lines) == 0 {
			first = number
		}
		stamp, text, _ := strings.Cut(string(record), " ")
		t, _ := time.Parse(time.RFC3339Nano, stamp)
		lines = append(lines, Line{Time: t, Text: text})
	})
	return lines, first, err
}

// Find looks through up to n lines for a text, ignoring upper and lower case. It
// returns the matching line numbers, and where to continue.
func (s *Store) Find(text string, from, n int) (matches []int, next int, err error) {
	want := []byte(Fold(text))
	var folded []byte
	return s.Match(from, n, func(body []byte) bool {
		folded = appendFolded(folded[:0], body)
		return bytes.Contains(folded, want)
	})
}

// Match looks through up to n lines for the ones that fit. The body is only valid
// during the call.
func (s *Store) Match(from, n int, fits func(body []byte) bool) (matches []int, next int, err error) {
	first, end := s.Bounds()
	from = max(from, first)
	next = from
	err = s.each(from, min(n, end-from), func(number int, record []byte) {
		_, body, _ := bytes.Cut(record, []byte(" "))
		if fits(body) {
			matches = append(matches, number)
		}
		next = number + 1
	})
	return matches, next, err
}

// each calls do for up to n lines. The record is only valid during the call.
func (s *Store) each(from, n int, do func(number int, record []byte)) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return errors.New("the log is closed")
	}
	first, next := s.bounds()
	from = max(from, first)
	end := min(from+n, next)

	for _, p := range s.pieces {
		if from >= end {
			break
		}
		if from >= p.first+p.lines {
			continue
		}
		skip := from - p.first
		start := p.index[skip/indexEvery]
		reader := bufio.NewReaderSize(io.NewSectionReader(p.file, start, p.size-start), 64<<10)
		number := p.first + skip/indexEvery*indexEvery
		var long []byte
		for number < min(end, p.first+p.lines) {
			part, err := reader.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				long = append(long, part...) // the line is longer than the buffer
				continue
			}
			if err != nil {
				return fmt.Errorf("read the log file: %w", err)
			}
			if len(long) > 0 {
				long = append(long, part...)
				part = long
			}
			if number >= from {
				do(number, part[:len(part)-1])
			}
			long = long[:0]
			number++
		}
		from = number
	}
	return nil
}

// Close deletes everything.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pieces {
		p.file.Close()
	}
	s.pieces, s.closed = nil, true
}

// Fold makes A-Z lower case. The length never changes, so a position in the
// folded text is the same position in the original.
func Fold(s string) string { return string(appendFolded(nil, []byte(s))) }

func appendFolded(to, from []byte) []byte {
	for _, b := range from {
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		to = append(to, b)
	}
	return to
}
