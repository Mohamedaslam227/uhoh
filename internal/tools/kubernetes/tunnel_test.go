package kubernetes

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tool"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// tunnelServer answers like Kubernetes does. Behind port 5432, everything you
// send comes back. Behind other ports there is nothing.
func tunnelServer(t *testing.T, useWebsocket bool) *Cluster {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/namespaces/shop/pods/db-0/portforward") {
			http.Error(w, "wrong path "+r.URL.Path, http.StatusNotFound)
			return
		}
		streams := make(chan httpstream.Stream, 2)
		accept := func(s httpstream.Stream, _ <-chan struct{}) error {
			streams <- s
			return nil
		}
		var conn httpstream.Connection
		if r.Header.Get("Upgrade") == "websocket" {
			if !useWebsocket {
				http.Error(w, "this old cluster knows only SPDY", http.StatusBadRequest)
				return
			}
			upgrader := gorilla.Upgrader{Subprotocols: []string{"SPDY/3.1+portforward.k8s.io"}}
			socket, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			conn, err = spdy.NewServerConnection(portforward.NewTunnelingConnection("server", socket), accept)
			if err != nil {
				t.Error(err)
				return
			}
		} else {
			if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
				t.Error(err)
				return
			}
			conn = spdy.NewResponseUpgrader().UpgradeResponse(w, r, accept)
		}
		if conn == nil {
			return
		}
		defer conn.Close()
		problems, data := <-streams, <-streams
		if port := data.Headers().Get(corev1.PortHeader); port != "5432" {
			fmt.Fprintf(problems, "connection refused on port %s", port)
			problems.Close()
			time.Sleep(50 * time.Millisecond)
			return
		}
		io.Copy(data, data)
		<-conn.CloseChan()
	}))
	t.Cleanup(server.Close)
	config := &rest.Config{Host: server.URL}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{client: client, rest: client.CoreV1().RESTClient(), config: config}
}

func TestDialPod(t *testing.T) {
	t.Run("new cluster", func(t *testing.T) { testDialPod(t, tunnelServer(t, true)) })
	t.Run("old cluster", func(t *testing.T) { testDialPod(t, tunnelServer(t, false)) })
}

func testDialPod(t *testing.T, c *Cluster) {
	conn, err := c.DialPod(t.Context(), "shop", "db-0", 5432)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	big := strings.Repeat("hello ", 50_000)
	go io.WriteString(conn, big)
	got := make([]byte, len(big))
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != big {
		t.Errorf("the data did not come back: %v", err)
	}

	// Database code depends on time limits, which a plain tunnel ignores.
	conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, err := conn.Read(got); err == nil {
		t.Error("the time limit did not work")
	}
}

func TestDialPodExplainsProblems(t *testing.T) {
	c := tunnelServer(t, true)
	conn, err := c.DialPod(t.Context(), "shop", "db-0", 1234)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "connection refused on port 1234") {
		t.Errorf("got %v", err)
	}
	if _, err := c.DialPod(t.Context(), "shop", "other", 5432); err == nil {
		t.Error("a missing pod must be an error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.DialPod(ctx, "shop", "db-0", 5432); err == nil {
		t.Error("must stop when cancelled")
	}
}

func named(t *testing.T, name string) tool.Tool {
	t.Helper()
	found, ok := tools.Named(name)
	if !ok {
		t.Fatalf("there is no tool %q", name)
	}
	return found
}

func TestDatabaseIn(t *testing.T) {
	secret := &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "user"}}
	for name, tt := range map[string]struct {
		container corev1.Container
		kind      classify.Kind
		want      Database
	}{
		"plain settings": {corev1.Container{Env: []corev1.EnvVar{{Name: "POSTGRES_USER", Value: "shop"}, {Name: "POSTGRES_DB", Value: "orders"}, {Name: "POSTGRES_PASSWORD", Value: "secret"}}},
			"postgres", Database{Kind: "postgres", Port: 5432, User: "shop", Name: "orders"}},
		"user from a Secret": {corev1.Container{Env: []corev1.EnvVar{{Name: "POSTGRES_USER", ValueFrom: secret}}}, "postgres", Database{Kind: "postgres", Port: 5432}},
		"other port":         {corev1.Container{Ports: []corev1.ContainerPort{{ContainerPort: 7000}}}, "redis", Database{Kind: "redis", Port: 7000, Source: Listed}},
		"many ports":         {corev1.Container{Ports: []corev1.ContainerPort{{ContainerPort: 16379}, {ContainerPort: 6379}}}, "redis", Database{Kind: "redis", Port: 6379, Source: Listed}},
		"port in the command": {corev1.Container{Args: []string{"redis-server", "--protected-mode", "no", "--port", "16379", "--tls-port", "16380"}},
			"redis", Database{Kind: "redis", Port: 16379, Source: Set}},
		"port in a script": {corev1.Container{Command: []string{"sh", "-c", "exec valkey-server --port 7001 --save ''"}, Ports: []corev1.ContainerPort{{ContainerPort: 6379}}},
			"redis", Database{Kind: "redis", Port: 7001, Source: Set}},
		"port in a health check": {corev1.Container{LivenessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"redis-cli", "-h", "localhost", "-p", "7002", "ping"}}}}},
			"redis", Database{Kind: "redis", Port: 7002, Source: Set}},
		"only encrypted":  {corev1.Container{Args: []string{"redis-server", "--port", "0", "--tls-port", "6390"}}, "redis", Database{Kind: "redis", Port: 6390, Source: Set}},
		"postgres port":   {corev1.Container{Args: []string{"-c", "max_connections=250", "-c", "port=5433"}}, "postgres", Database{Kind: "postgres", Port: 5433, Source: Set}},
		"postgres PGPORT": {corev1.Container{Env: []corev1.EnvVar{{Name: "PGPORT", Value: "5434"}}}, "postgres", Database{Kind: "postgres", Port: 5434, Source: Set}},
	} {
		if got := databaseIn(tt.container, named(t, tt.kind)); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tt.want)
		}
	}
}
