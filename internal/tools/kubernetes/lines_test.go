package kubernetes

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestReadLines(t *testing.T) {
	long := strings.Repeat("x", 200_000)
	for name, tt := range map[string]struct {
		in   string
		want []string
	}{
		"two lines":                  {"one\ntwo\n", []string{"one", "two"}},
		"last line without a break":  {"one\ntwo", []string{"one", "two"}},
		"Windows line breaks":        {"one\r\ntwo\r\n", []string{"one", "two"}},
		"an empty line is a line":    {"one\n\ntwo\n", []string{"one", "", "two"}},
		"a very long line":           {long + "\nend\n", []string{long, "end"}},
		"nothing":                    {"", nil},
		"spaces at the start remain": {"  at main.go:7\n", []string{"  at main.go:7"}},
	} {
		var got []string
		err := readLines(strings.NewReader(tt.in), func(line string) { got = append(got, line) })
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %d lines, want %d", name, len(got), len(tt.want))
		}
	}
}

func TestReadLinesReportsABrokenStream(t *testing.T) {
	broken := errors.New("connection lost")
	var got []string
	err := readLines(io.MultiReader(strings.NewReader("one\nhal"), iotest.ErrReader(broken)), func(line string) { got = append(got, line) })
	if !errors.Is(err, broken) {
		t.Errorf("got error %v, want connection lost", err)
	}
	if !slices.Equal(got, []string{"one", "hal"}) {
		t.Errorf("got %q, want the half line too", got)
	}
}

func TestReadLinesDoesNotWaitForTheEnd(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	lines := make(chan string, 1)
	go readLines(reader, func(line string) { lines <- line })
	go io.WriteString(writer, "first\n") // the stream stays open
	select {
	case <-lines:
	case <-time.After(2 * time.Second):
		t.Error("a line must be shown when it arrives, not when the stream ends")
	}
}
