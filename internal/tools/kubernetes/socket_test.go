package kubernetes

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools/postgres"
	"github.com/Mohamedaslam227/uhoh/internal/tools/redis"
)

// execServer runs the command that Kubernetes would run in the pod.
func execServer(t *testing.T, prepare func(command []string) *exec.Cmd) *Cluster {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !strings.HasSuffix(r.URL.Path, "/namespaces/shop/pods/db-0/exec") || q.Get("container") != "postgres" {
			http.Error(w, "wrong address "+r.URL.String(), http.StatusNotFound)
			return
		}
		upgrader := gorilla.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer socket.Close()
		cmd := prepare(q["command"])
		stdin, _ := cmd.StdinPipe()
		stdout, _ := cmd.StdoutPipe()
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Error(err)
			return
		}
		go func() {
			defer stdin.Close()
			for { // the first byte says which stream it is
				_, data, err := socket.ReadMessage()
				if err != nil || len(data) > 0 && data[0] == 255 {
					return
				}
				if len(data) > 0 && data[0] == 0 {
					stdin.Write(data[1:])
				}
			}
		}()
		for buffer := make([]byte, 8192); ; {
			n, err := stdout.Read(buffer[1:])
			if n > 0 {
				buffer[0] = 1
				socket.WriteMessage(gorilla.BinaryMessage, buffer[:n+1])
			}
			if err != nil {
				break
			}
		}
		status := `{"status":"Success"}`
		if err := cmd.Wait(); err != nil {
			status = `{"status":"Failure","reason":"NonZeroExitCode","message":"it failed"}`
		}
		if stderr.Len() > 0 {
			socket.WriteMessage(gorilla.BinaryMessage, append([]byte{2}, stderr.String()...))
		}
		socket.WriteMessage(gorilla.BinaryMessage, append([]byte{3}, status...))
		socket.WriteMessage(gorilla.CloseMessage, gorilla.FormatCloseMessage(gorilla.CloseNormalClosure, ""))
	}))
	t.Cleanup(server.Close)
	config := &rest.Config{Host: server.URL}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{client: client, rest: client.CoreV1().RESTClient(), config: config}
}

var inPod = Database{Kind: "postgres", Container: "postgres", Port: 5432}

// Each way that a container may have to reach the socket.
func TestDialSocket(t *testing.T) {
	for _, program := range []string{"perl", "python3", "socat"} {
		t.Run(program, func(t *testing.T) {
			path, err := exec.LookPath(program)
			if err != nil {
				t.Skip(program + " is not on this computer")
			}
			if program == "python3" { // it may be a script that starts the real one
				out, _ := exec.Command(path, "-c", "import sys; print(sys.executable)").Output()
				path = strings.TrimSpace(string(out))
			}
			dir := t.TempDir()
			listener, err := net.Listen("unix", filepath.Join(dir, ".s.PGSQL.6543")) // not the usual port
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			os.WriteFile(filepath.Join(dir, ".s.PGSQL.6543.lock"), nil, 0o600) // Postgres has this too
			left := make(chan bool, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				io.Copy(conn, conn)
				conn.Close()
				left <- true
			}()

			// A container with nothing but this program.
			bin := t.TempDir()
			for name, target := range map[string]string{program: path, "sh": "/bin/sh", "grep": "/bin/grep"} {
				os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexec "+target+` "$@"`), 0o700)
			}
			c := execServer(t, func(command []string) *exec.Cmd {
				cmd := exec.Command(command[0], command[1:]...)
				cmd.Env = []string{"PATH=" + bin, "HOME=" + os.Getenv("HOME"), "PGHOST=" + dir, "POSTGRES_USER=shop", "POSTGRES_PASSWORD=secret"}
				return cmd
			})

			conn, err := c.DialSocket(t.Context(), "shop", "db-0", inPod)
			if err != nil {
				t.Fatal(err)
			}
			if conn.User != "shop" || conn.Name != "" || conn.Port != 6543 {
				t.Errorf("user %q, database %q, port %d", conn.User, conn.Name, conn.Port)
			}
			big := strings.Repeat("hello\x00\n", 50_000)
			go io.WriteString(conn, big)
			got := make([]byte, len(big))
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := io.ReadFull(conn, got); err != nil || string(got) != big {
				t.Fatalf("the data did not come back: %v", err)
			}
			conn.Close()
			select {
			case <-left: // nothing keeps running in the pod
			case <-time.After(5 * time.Second):
				t.Error("the program in the pod did not stop")
			}
		})
	}
}

func TestDialSocketExplainsProblems(t *testing.T) {
	c := execServer(t, func(command []string) *exec.Cmd {
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Env = append(os.Environ(), "PGHOST="+t.TempDir())
		return cmd
	})
	if matches, _ := filepath.Glob("/tmp/.s.PGSQL.*"); len(matches) == 0 {
		if _, err := c.DialSocket(t.Context(), "shop", "db-0", inPod); err == nil || !strings.Contains(err.Error(), "no Postgres socket") {
			t.Errorf("got %v", err)
		}
	}
	slow := execServer(t, func([]string) *exec.Cmd { return exec.Command("sleep", "5") })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := slow.DialSocket(ctx, "shop", "db-0", inPod); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

// The port is only in a settings file, so the running server has to tell.
func TestRedisPortFromTheRunningServer(t *testing.T) {
	path, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server is not on this computer")
	}
	dir := t.TempDir()
	settings := filepath.Join(dir, "redis.conf")
	os.WriteFile(settings, []byte("port 17391\nbind 127.0.0.1\nsave \"\"\ndir "+dir+"\n"), 0o600)
	server := exec.Command(path, settings)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }()
	c := execServer(t, func(command []string) *exec.Cmd {
		// This computer may run other servers, so look only at ours.
		command[2] = strings.Replace(command[2], "[0-9]*", strconv.Itoa(server.Process.Pid), 1)
		return exec.Command(command[0], command[1:]...)
	})
	port := 0
	for range 50 {
		if port, err = c.runningPort(t.Context(), "shop", "db-0", "postgres", redis.Tool.RunningPort); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || port != 17391 {
		t.Errorf("port %d, %v", port, err)
	}
}

// Like CloudNativePG: psql in the pod needs no password, everybody else does.
// Use an empty, temporary container. The user is the one it runs commands as:
//
//	docker run --rm -d --name uhoh-pg -u postgres -e POSTGRES_PASSWORD=right -e POSTGRES_INITDB_ARGS="--auth-local=peer --auth-host=scram-sha-256" postgres:16-alpine
//	docker exec uhoh-pg psql -c 'create database shop'
//	UHOH_TEST_POSTGRES_CONTAINER=uhoh-pg go test -run Inside ./internal/tools/kubernetes
func TestPostgresInsideThePod(t *testing.T) {
	container := os.Getenv("UHOH_TEST_POSTGRES_CONTAINER")
	if container == "" {
		t.Skip("set UHOH_TEST_POSTGRES_CONTAINER to run this")
	}
	c := execServer(t, func(command []string) *exec.Cmd {
		return exec.Command("docker", append([]string{"exec", "-i", container}, command...)...)
	})
	dial := func(ctx context.Context) (net.Conn, error) { return c.DialSocket(ctx, "shop", "db-0", inPod) }
	s, err := postgres.Open(t.Context(), dial, tool.Login{User: "postgres", Inside: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Login().Database; got != "shop" {
		t.Errorf("opened database %q, not the one with the data", got)
	}
	for _, tab := range s.Tabs() {
		if _, err := s.Load(t.Context(), tool.Request{Tab: tab}); err != nil {
			t.Errorf("%s: %v", tab, err)
		}
	}
	page, err := s.Load(t.Context(), tool.Request{Query: "select repeat('x', 100) from generate_series(1, 4000)"})
	if err != nil || len(page.Grid.Rows) != 4000 {
		t.Errorf("%d rows, %v", len(page.Grid.Rows), err)
	}
	for _, sql := range []string{"copy (select 1) to program 'touch /tmp/bad'", "create table bad (i int)", "/* select */ do $$ begin end $$"} {
		if _, err := s.Load(t.Context(), tool.Request{Query: sql}); err == nil || !strings.Contains(err.Error(), "only reads") {
			t.Errorf("%s: got %v", sql, err)
		}
	}
	if _, err := postgres.Open(t.Context(), dial, tool.Login{User: "somebody", Inside: true}); err == nil {
		t.Error("another user must be refused")
	}
	s.Close()
	time.Sleep(500 * time.Millisecond)
	out, _ := exec.Command("docker", "exec", container, "ps", "-o", "args").Output()
	if slices.ContainsFunc(strings.Split(string(out), "\n"), func(l string) bool { return strings.HasPrefix(l, "nc local:") }) {
		t.Errorf("a program is still running in the pod:\n%s", out)
	}
}
