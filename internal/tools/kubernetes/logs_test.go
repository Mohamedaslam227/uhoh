package kubernetes

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCleanLog(t *testing.T) {
	got := cleanLog("\x1b[31mERROR\x1b[0m\tbad \x1b]0;title\x07 \x07beep")
	if want := "ERROR    bad  beep"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The container restarts in the middle. No line may be lost or shown twice.
func TestStreamLogsContinuesAfterARestart(t *testing.T) {
	stamp := func(second int, text string) string {
		return time.Date(2026, 1, 1, 10, 0, second, 5, time.UTC).Format(time.RFC3339Nano) + " " + text + "\n"
	}
	connections := 0
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/log") {
			fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","status":{"phase":"Running"}}`)
			return
		}
		q := r.URL.Query()
		switch connections++; connections {
		case 1:
			if q.Get("tailLines") != "100" || q.Get("follow") != "true" {
				t.Errorf("must start with the last lines: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, stamp(1, "one")+stamp(2, "two"))
		case 2:
			if q.Get("sinceTime") != "2026-01-01T10:00:02Z" {
				t.Errorf("must continue from the last line: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, stamp(2, "two")+stamp(3, "three"))
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var lines []string
	status := ""
	c.StreamLogs(ctx, LogQuery{Namespace: "shop", Pod: "web", Container: "app", Tail: 100}, LogOutput{
		Line:   func(_ time.Time, text string) { lines = append(lines, text) },
		Status: func(text string, _ bool) { status = text },
	})
	if want := []string{"one", "two", "three"}; !slices.Equal(lines, want) {
		t.Errorf("got %q, want %q", lines, want)
	}
	if !strings.Contains(status, "no longer exists") {
		t.Errorf("last status %q", status)
	}
}

func TestStreamLogsBeforeTheLastRestart(t *testing.T) {
	restarted := true
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("previous") != "true" || q.Has("follow") || q.Has("tailLines") {
			t.Errorf("asked for %s", r.URL.RawQuery)
		}
		if !restarted {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400,"message":"previous terminated container not found"}`)
			return
		}
		fmt.Fprint(w, "2026-01-01T10:00:00Z out of memory\n")
	})
	read := func() (lines []string, status string) {
		c.StreamLogs(t.Context(), LogQuery{Namespace: "shop", Pod: "web", Container: "app", Tail: -1, Previous: true}, LogOutput{
			Line:   func(_ time.Time, text string) { lines = append(lines, text) },
			Status: func(text string, _ bool) { status = text },
		})
		return lines, status
	}
	if lines, status := read(); !slices.Equal(lines, []string{"out of memory"}) || !strings.Contains(status, "before the last restart") {
		t.Errorf("got %q, %q", lines, status)
	}
	restarted = false
	if lines, status := read(); len(lines) != 0 || !strings.Contains(status, "has not restarted") {
		t.Errorf("got %q, %q", lines, status)
	}
}
