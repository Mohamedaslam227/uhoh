package logstore

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T, limit, pieceSize int64) *Store {
	t.Helper()
	s, err := open(t.TempDir(), limit, pieceSize)
	if err != nil {
		t.Fatal(err)
	}
	s.freeDisk = func(string) (int64, error) { return 1 << 40, nil }
	t.Cleanup(s.Close)
	return s
}

func fill(t *testing.T, s *Store, from, n int) {
	t.Helper()
	for i := from; i < from+n; i++ {
		if err := s.Add(Line{Time: time.Unix(int64(i), 0), Text: fmt.Sprintf("line %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLinesFromAnyPlace(t *testing.T) {
	s := testStore(t, 1<<20, 4000) // about 130 lines in each piece
	fill(t, s, 0, 1000)
	for _, from := range []int{0, 1, 99, 100, 101, 129, 130, 131, 500, 990} {
		lines, err := s.Lines(from, 20)
		if err != nil || len(lines) != min(20, 1000-from) {
			t.Fatalf("from %d: %d lines, %v", from, len(lines), err)
		}
		for i, l := range lines {
			if want := fmt.Sprintf("line %d", from+i); l.Text != want || l.Time.Unix() != int64(from+i) {
				t.Errorf("from %d: got %q at %v, want %q", from, l.Text, l.Time, want)
			}
		}
	}
}

func TestOldLinesAreDropped(t *testing.T) {
	s := testStore(t, 12000, 4000) // room for 3 pieces
	fill(t, s, 0, 2000)
	first, next := s.Bounds()
	if next != 2000 || first == 0 || next-first > 450 {
		t.Fatalf("keeps %d to %d", first, next)
	}
	lines, err := s.Lines(0, 1)
	if err != nil || lines[0].Text != fmt.Sprintf("line %d", first) {
		t.Errorf("oldest is %+v, want line %d, %v", lines, first, err)
	}
}

func TestDropsEarlyWhenTheDiskIsNearlyFull(t *testing.T) {
	s := testStore(t, 1<<30, 4000)
	s.freeDisk = func(string) (int64, error) { return 100, nil }
	fill(t, s, 0, 2000)
	if len(s.pieces) > 2 {
		t.Errorf("keeps %d pieces on a full disk", len(s.pieces))
	}
}

func TestFind(t *testing.T) {
	s := testStore(t, 1<<20, 4000)
	fill(t, s, 0, 300)
	s.Add(Line{Text: "ERROR payment failed"})
	s.Add(Line{Text: strings.Repeat("x", 200_000) + " an error at the end"}) // longer than the buffer
	fill(t, s, 302, 300)

	var all []int
	for next := 0; next < 602; { // in small steps, like the screen does
		var matches []int
		var err error
		if matches, next, err = s.Find("Error", next, 50); err != nil {
			t.Fatal(err)
		}
		all = append(all, matches...)
	}
	if !slices.Equal(all, []int{300, 301}) {
		t.Errorf("found %v, want 300 and 301", all)
	}
	// Times are stored next to the text, but are not searched.
	if matches, _, _ := s.Find("1970", 0, 1000); len(matches) != 0 {
		t.Errorf("found the time in %v", matches)
	}
}

func TestLeavesNoFiles(t *testing.T) {
	s := testStore(t, 1<<20, 4000)
	fill(t, s, 0, 1000)
	files, err := os.ReadDir(s.dir)
	if err != nil || len(files) != 0 {
		t.Errorf("found %d files, so a crash would leave logs behind (%v)", len(files), err)
	}
}

// Run this with -race: one goroutine writes while others read.
func TestReadWhileWriting(t *testing.T) {
	s := testStore(t, 12000, 4000)
	var wait sync.WaitGroup
	wait.Go(func() {
		for i := range 5000 {
			s.Add(Line{Text: fmt.Sprintf("line %d", i)})
		}
	})
	for range 3 {
		wait.Go(func() {
			for range 300 {
				first, next := s.Bounds()
				if _, err := s.Lines(max(first, next-20), 20); err != nil {
					t.Error(err)
				}
				if _, _, err := s.Find("line", first, 100); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wait.Wait()
}

func BenchmarkAdd(b *testing.B) {
	s, err := open(b.TempDir(), defaultLimit, defaultPiece)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	line := Line{Time: time.Now(), Text: strings.Repeat("x", 200)}
	for b.Loop() {
		s.Add(line)
	}
}

func BenchmarkFind100kLines(b *testing.B) {
	s, err := open(b.TempDir(), defaultLimit, defaultPiece)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	for range 100_000 {
		s.Add(Line{Time: time.Now(), Text: strings.Repeat("x", 200)})
	}
	for b.Loop() {
		s.Find("error", 0, 100_000)
	}
}
