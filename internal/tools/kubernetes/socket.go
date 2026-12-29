package kubernetes

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// Socket is a connection to a server from inside its pod.
type Socket struct {
	net.Conn
	User, Name string // empty if the container doesn't say
	Port       int    // the port this server really uses
}

// DialSocket connects with the tool's InsideScript. Postgres, for example, often
// trusts who is in its pod, and wants a password only from outside.
func (c *Cluster) DialSocket(ctx context.Context, namespace, pod string, db Database) (*Socket, error) {
	t, _ := tools.Named(db.Kind)
	if t.InsideScript == "" {
		return nil, fmt.Errorf("%s has no way in from inside its pod", db.Kind)
	}
	command := []string{"sh", "-c", t.InsideScript, "uhoh", strconv.Itoa(db.Port)}
	executor, err := c.executor(namespace, pod, db.Container, command, true)
	if err != nil {
		return nil, err
	}

	// The connection lives longer than ctx, which is only for connecting.
	running, stop := context.WithCancel(context.Background())
	ours, theirs := net.Pipe()
	conn := &socketConn{tunnelConn: tunnelConn{Conn: theirs, reason: make(chan error, 1)}, stop: stop}
	go func() {
		defer stop()
		var problems limitedBuffer
		err := executor.StreamWithContext(running, remotecommand.StreamOptions{Stdin: ours, Stdout: ours, Stderr: &problems})
		if text := strings.TrimSpace(problems.String()); text != "" {
			err = errors.New(clean(text))
		}
		if err != nil {
			conn.reason <- err
		}
		ours.Close()
	}()

	// Waiting for the first line must end when ctx does.
	give := context.AfterFunc(ctx, func() { theirs.SetReadDeadline(time.Now()) })
	hello, err := readHello(conn)
	if !give() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("connect inside pod %s: %w", pod, err)
	}
	port, _ := strconv.Atoi(hello[3])
	return &Socket{Conn: conn, User: hello[1], Name: hello[2], Port: port}, nil
}

// executor prepares a command in a container, like kubectl exec.
func (c *Cluster) executor(namespace, pod, container string, command []string, stdin bool) (remotecommand.Executor, error) {
	request := c.rest.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container,
			Command:   command,
			Stdin:     stdin, Stdout: true, Stderr: true,
		}, scheme.ParameterCodec)

	// The same two ways as in tunnel.
	websocket, err := remotecommand.NewWebSocketExecutor(c.config, http.MethodGet, request.URL().String())
	if err != nil {
		return nil, fmt.Errorf("prepare to run a command in the pod: %w", err)
	}
	old, err := remotecommand.NewSPDYExecutor(c.config, http.MethodPost, request.URL())
	if err != nil {
		return nil, fmt.Errorf("prepare to run a command in the pod: %w", err)
	}
	executor, err := remotecommand.NewFallbackExecutor(websocket, old, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return nil, fmt.Errorf("prepare to run a command in the pod: %w", err)
	}
	return executor, nil
}

// runningPort looks at the processes in a container, because some servers show their
// real port in their process name.
func (c *Cluster) runningPort(ctx context.Context, namespace, pod, container string, title *regexp.Regexp) (int, error) {
	command := []string{"sh", "-c", `for f in /proc/[0-9]*/cmdline; do tr '\0' ' ' < "$f"; echo; done 2>/dev/null`}
	executor, err := c.executor(namespace, pod, container, command, false)
	if err != nil {
		return 0, err
	}
	var out, problems limitedBuffer
	out.limit = 64 << 10
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &out, Stderr: &problems}); err != nil {
		return 0, fmt.Errorf("look for the port in pod %s: %w", pod, err)
	}
	found := title.FindStringSubmatch(out.String())
	if found == nil {
		return 0, fmt.Errorf("no process in pod %s shows its port", pod)
	}
	return strconv.Atoi(found[1])
}

// readHello reads one line, and not a byte more, because the rest is for the tool.
func readHello(r io.Reader) ([]string, error) {
	var line []byte
	for b := make([]byte, 1); len(line) < 1000; {
		if _, err := io.ReadFull(r, b); err != nil {
			return nil, err
		}
		if b[0] == '\n' {
			break
		}
		line = append(line, b[0])
	}
	parts := strings.Split(string(line), "\t")
	if len(parts) != 4 || parts[0] != "uhoh" {
		return nil, fmt.Errorf("unexpected answer %q", clean(string(line)))
	}
	return parts, nil
}

type socketConn struct {
	tunnelConn
	stop context.CancelFunc
}

// Close ends the input, which makes the program in the pod stop by itself. If it
// doesn't, we end the whole request.
func (c *socketConn) Close() error {
	err := c.tunnelConn.Close()
	time.AfterFunc(3*time.Second, c.stop)
	return err
}

// limitedBuffer keeps only the first part of what a program writes.
type limitedBuffer struct {
	mu    sync.Mutex
	text  bytes.Buffer
	limit int // 500 bytes if 0
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text.Write(p[:min(len(p), max(0, cmp.Or(b.limit, 500)-b.text.Len()))])
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}
