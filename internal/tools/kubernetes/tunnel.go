package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// Database says how to reach the database in a pod.
type Database struct {
	Kind      classify.Kind
	Container string
	Port      int
	Source    PortSource
	// What the pod's own settings say. Empty if they come from a Secret, because
	// we never read those. There is no password here for the same reason.
	User, Name string
}

// PortSource says how sure we are of a port.
type PortSource int

const (
	Guessed PortSource = iota // only the usual port of this database
	Listed                    // in the pod's port list, which is not always right
	Set                       // in the command, a health check or the environment
)

// PortText is the port for the screen, with a question mark if we only guess it.
func PortText(port int, source PortSource) string {
	if source == Guessed {
		return strconv.Itoa(port) + "?"
	}
	return strconv.Itoa(port)
}

// FindDatabase looks at a pod's containers.
func (c *Cluster) FindDatabase(ctx context.Context, namespace, pod string) (Database, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	p, err := c.client.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return Database{}, fmt.Errorf("get pod %s: %w", pod, err)
	}
	for _, container := range p.Spec.Containers {
		t, ok := tools.Named(containerKind(container))
		if !ok {
			continue
		}
		d := databaseIn(container, t)
		if t.RunningPort != nil && d.Source != Set {
			// Its settings may be in a file, but a running server knows.
			if port, err := c.runningPort(ctx, namespace, pod, container.Name, t.RunningPort); err == nil {
				d.Port, d.Source = port, Set
			}
		}
		return d, nil
	}
	return Database{}, fmt.Errorf("uhoh knows no server in pod %s", pod)
}

func databaseIn(container corev1.Container, t tool.Tool) Database {
	d := Database{Kind: t.Name, Container: container.Name, Port: t.Port}
	usual := false
	for _, port := range container.Ports {
		usual = usual || int(port.ContainerPort) == d.Port
	}
	if usual {
		d.Source = Listed
	}
	if len(container.Ports) == 1 && !usual {
		d.Source = Listed
		d.Port = int(container.Ports[0].ContainerPort)
	}
	set := func(text string) bool {
		port, err := strconv.Atoi(text)
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		d.Port, d.Source = port, Set
		return true
	}
	for _, env := range container.Env {
		switch {
		case slices.Contains(t.UserEnv, env.Name):
			d.User = env.Value
		case slices.Contains(t.DatabaseEnv, env.Name):
			d.Name = env.Value
		case t.PortEnv != "" && env.Name == t.PortEnv:
			set(env.Value)
		}
	}

	// The command knows best. Many pods don't list their port at all.
	commands := []string{startCommand(container)}
	for _, probe := range []*corev1.Probe{container.ReadinessProbe, container.LivenessProbe, container.StartupProbe} {
		if probe != nil && probe.Exec != nil {
			commands = append(commands, strings.Join(probe.Exec.Command, " "))
		}
	}
	for _, command := range commands {
		// Port 0 means that only encrypted connections are welcome.
		if set(portIn(command, t.PortSetting)) || set(portIn(command, t.TLSPort)) {
			break
		}
	}
	return d
}

// portIn returns what the expression finds in a command, or "".
func portIn(command string, setting *regexp.Regexp) string {
	if setting == nil {
		return ""
	}
	if found := setting.FindStringSubmatch(command); found != nil {
		return found[1]
	}
	return ""
}

// DialPod opens a connection to a port in a pod, the way kubectl port-forward
// does. No port is opened on this computer, so nobody else here can use it.
func (c *Cluster) DialPod(ctx context.Context, namespace, pod string, port int) (net.Conn, error) {
	type answer struct {
		conn net.Conn
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		conn, err := c.tunnel(namespace, pod, port)
		done <- answer{conn, err}
	}()
	select {
	case a := <-done:
		return a.conn, a.err
	case <-ctx.Done():
		go func() { // it may still succeed, but nobody wants it any more
			if a := <-done; a.conn != nil {
				a.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

func (c *Cluster) tunnel(namespace, pod string, port int) (net.Conn, error) {
	url := c.rest.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("portforward").URL()

	// New clusters use WebSocket. Older ones and some proxies only know SPDY.
	websocket, err := portforward.NewSPDYOverWebsocketDialerForStreaming(url, c.config)
	if err != nil {
		return nil, fmt.Errorf("prepare the tunnel: %w", err)
	}
	transport, upgrader, err := spdy.RoundTripperFor(c.config)
	if err != nil {
		return nil, fmt.Errorf("prepare the tunnel: %w", err)
	}
	old := spdy.NewDialerForStreaming(upgrader, &http.Client{Transport: transport}, http.MethodPost, url)
	dialer := portforward.NewFallbackDialerForStreaming(websocket, old, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	connection, _, err := dialer.Dial(portforward.PortForwardProtocolV1Name)
	if err != nil {
		return nil, fmt.Errorf("open a tunnel to pod %s: %w", pod, err)
	}

	headers := http.Header{}
	headers.Set(corev1.PortHeader, strconv.Itoa(port))
	headers.Set(corev1.PortForwardRequestIDHeader, "0")
	headers.Set(corev1.StreamType, corev1.StreamTypeError)
	problems, err := connection.CreateStream(headers)
	if err != nil {
		connection.Close()
		return nil, fmt.Errorf("open a tunnel to pod %s: %w", pod, err)
	}
	problems.Close() // we only listen on this one
	headers.Set(corev1.StreamType, corev1.StreamTypeData)
	data, err := connection.CreateStream(headers)
	if err != nil {
		connection.Close()
		return nil, fmt.Errorf("open a tunnel to pod %s: %w", pod, err)
	}

	// A tunnel has no time limits, but database code needs them. So we give it one
	// end of a pipe, which does, and copy between the other end and the tunnel.
	ours, theirs := net.Pipe()
	conn := &tunnelConn{Conn: theirs, reason: make(chan error, 1)}
	go func() {
		if text, _ := io.ReadAll(io.LimitReader(problems, 2000)); len(text) > 0 {
			conn.reason <- errors.New(clean(string(text)))
			ours.Close()
		}
	}()
	go func() {
		io.Copy(data, ours)
		connection.Close() // also ends the copy below
	}()
	go func() {
		io.Copy(ours, data)
		ours.Close()
	}()
	return conn, nil
}

// tunnelConn explains why the tunnel broke, instead of just "EOF".
type tunnelConn struct {
	net.Conn
	reason chan error
}

func (c *tunnelConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil {
		select {
		case reason := <-c.reason:
			c.reason <- reason // for the next read
			return n, &net.OpError{Op: "tunnel", Net: "pod", Err: reason}
		default:
		}
	}
	return n, err
}
