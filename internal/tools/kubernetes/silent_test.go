package kubernetes

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// After sleep or a VPN change, a connection can die without a word. The logs must
// notice it soon, say so, and continue on a new connection.
func TestStreamLogsNoticesADeadConnection(t *testing.T) {
	t.Setenv("HTTP2_READ_IDLE_TIMEOUT_SECONDS", "1")
	t.Setenv("HTTP2_PING_TIMEOUT_SECONDS", "1")
	var streams atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s line %d\n", time.Now().UTC().Format(time.RFC3339Nano), streams.Add(1))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	// Everything goes through here, and the first connection goes silent.
	gate, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var silent atomic.Bool
	var open sync.Map
	defer func() {
		gate.Close()
		open.Range(func(c, _ any) bool { c.(net.Conn).Close(); return true })
	}()
	go func() {
		for first := true; ; first = false {
			in, err := gate.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", server.Listener.Addr().String())
			if err != nil {
				in.Close()
				return
			}
			open.Store(in, true)
			open.Store(out, true)
			for _, way := range [][2]net.Conn{{in, out}, {out, in}} {
				go io.Copy(writerFunc(func(b []byte) (int, error) {
					if first && silent.Load() {
						return len(b), nil // lost on the way
					}
					return way[1].Write(b)
				}), way[0])
			}
		}
	}()

	file := filepath.Join(t.TempDir(), "config")
	os.WriteFile(file, fmt.Appendf(nil, `{"apiVersion": "v1", "kind": "Config", "current-context": "a",
		"clusters": [{"name": "a", "cluster": {"server": "https://%s", "insecure-skip-tls-verify": true}}],
		"contexts": [{"name": "a", "context": {"cluster": "a", "user": "a"}}], "users": [{"name": "a", "user": {}}]}`, gate.Addr()), 0o600)
	t.Setenv("KUBECONFIG", file)
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var lines, problems []string
	c.StreamLogs(ctx, LogQuery{Namespace: "shop", Pod: "web", Container: "app", Tail: 10}, LogOutput{
		Line: func(_ time.Time, text string) {
			lines = append(lines, text)
			silent.Store(true)
			if len(lines) == 2 {
				cancel()
			}
		},
		Status: func(text string, problem bool) {
			if problem {
				problems = append(problems, text)
			}
		},
	})
	if len(lines) != 2 || lines[1] != "line 2" {
		t.Errorf("got %q, want a second line on a new connection", lines)
	}
	if len(problems) != 1 || problems[0] != "lost the connection to the cluster, connecting again" {
		t.Errorf("said %q", problems)
	}
}

func TestDeadConnectionLimits(t *testing.T) {
	t.Setenv("HTTP2_READ_IDLE_TIMEOUT_SECONDS", "")
	t.Setenv("HTTP2_PING_TIMEOUT_SECONDS", "20")
	noticeDeadConnections()
	if idle, ping := os.Getenv("HTTP2_READ_IDLE_TIMEOUT_SECONDS"), os.Getenv("HTTP2_PING_TIMEOUT_SECONDS"); idle != "5" || ping != "20" {
		t.Errorf("idle %q, ping %q: the user's own value must win", idle, ping)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }
