package redis

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// startServer runs a real, temporary Redis or Valkey. Tests are skipped without one.
func startServer(t *testing.T, args ...string) (*redis.Client, tool.DialFunc) {
	t.Helper()
	path, err := exec.LookPath("redis-server")
	if err != nil {
		if path, err = exec.LookPath("valkey-server"); err != nil {
			t.Skip("needs redis-server on this computer")
		}
	}
	dir, err := os.MkdirTemp("/tmp", "uhoh") // t.TempDir is too long for a socket on a Mac
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := dir + "/s"
	server := exec.Command(path, append([]string{"--port", "0", "--unixsocket", socket, "--dir", dir, "--save", ""}, args...)...)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Process.Kill(); server.Wait() })
	dial := func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "unix", socket) }
	for range 100 {
		if c, err := dial(t.Context()); err == nil {
			c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	admin := redis.NewClient(&redis.Options{Network: "unix", Addr: socket, Password: "right"})
	t.Cleanup(func() { admin.Close() })
	return admin, dial
}

func open1(t *testing.T, dial tool.DialFunc, login tool.Login) (*Session, func(tool.Request) tool.Page) {
	t.Helper()
	s, err := Open(t.Context(), dial, login)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, func(r tool.Request) tool.Page {
		t.Helper()
		page, err := s.Load(t.Context(), r)
		if err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
		for _, row := range page.Grid.Rows {
			if len(row.Cells) != len(page.Grid.Columns) {
				t.Fatalf("%+v: %d cells for %d columns", r, len(row.Cells), len(page.Grid.Columns))
			}
		}
		return page
	}
}

func cells(p tool.Page) string {
	var lines []string
	for _, r := range p.Grid.Rows {
		lines = append(lines, strings.Join(r.Cells, " "))
	}
	return strings.ReplaceAll(strings.Join(lines, "\n"), tool.Null, "-")
}

func TestLogin(t *testing.T) {
	_, dial := startServer(t, "--requirepass", "right")
	for _, login := range []tool.Login{{}, {Password: "wrong"}, {User: "nobody", Password: "right"}, {Password: "right", Database: "x"}, {Password: "right", Database: "99"}} {
		_, err := Open(t.Context(), dial, login)
		var needs *tool.LoginError
		if !errors.As(err, &needs) {
			t.Errorf("%+v: got %v, want a login error", login, err)
		}
	}
	open1(t, dial, tool.Login{Password: "right"})
	open1(t, dial, tool.Login{User: "default", Password: "right", Database: "3"})
}

// The server accepts only encrypted connections. We must find that out ourselves.
func TestEncrypted(t *testing.T) {
	_, plain := startServer(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			outside, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer outside.Close()
				if outside.(*tls.Conn).Handshake() != nil {
					return
				}
				inside, _ := plain(context.Background())
				go io.Copy(inside, outside)
				io.Copy(outside, inside)
			}()
		}
	}()
	_, load := open1(t, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	}, tool.Login{})
	load(tool.Request{Tab: "Overview"})
}

func TestPages(t *testing.T) {
	admin, dial := startServer(t, "--enable-debug-command", "yes")
	ctx := t.Context()
	pipe := admin.Pipeline()
	for i := range 250 {
		pipe.Set(ctx, fmt.Sprintf("user:%d:name", i), "x", 0)
		pipe.HSet(ctx, "big:hash", fmt.Sprint("f", i), i)
		pipe.RPush(ctx, "big:list", i)
		pipe.ZAdd(ctx, "zset", redis.Z{Score: float64(i), Member: fmt.Sprint("m", i)})
		pipe.SAdd(ctx, "set", fmt.Sprint("s", i))
	}
	pipe.Set(ctx, "json", `{"b":[1,2]}`, time.Hour)
	pipe.Set(ctx, "huge", strings.Repeat("x", 500_000), 0)
	pipe.Set(ctx, "lonely:one:key", "x", 0)
	for i := range 20 {
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: "orders", Values: map[string]any{"id": i, "amount": 5}})
	}
	pipe.XGroupCreate(ctx, "orders", "billing", "0")
	pipe.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "billing", Consumer: "worker-1", Streams: []string{"orders", ">"}, Count: 6})
	pipe.Do(ctx, "SELECT", 3)
	pipe.Set(ctx, "elsewhere", 1, 0)
	pipe.Do(ctx, "SELECT", 0)
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	before := admin.Do(ctx, "DEBUG", "DIGEST").String()

	s, load := open1(t, dial, tool.Login{})
	for _, tab := range s.Tabs() {
		load(tool.Request{Tab: tab})
	}
	if got := cells(load(tool.Request{Tab: "Streams"})); !strings.HasPrefix(got, "orders 14 6 ") {
		t.Errorf("streams: %s", got)
	}
	stream := load(tool.Request{Tab: "Streams", Path: []string{"orders"}})
	if got := strings.Join(stream.Above[0].Rows[0].Cells[:3], " "); got != "billing 14 6" {
		t.Errorf("groups: %s", got)
	}
	if got := strings.Join(stream.Above[1].Rows[0].Cells[:2], " "); got != "worker-1 6" {
		t.Errorf("workers: %s", got)
	}
	if got := stream.Grid.Rows[0].Cells[2]; got != "amount=5  id=19" {
		t.Errorf("latest message: %s", got)
	}

	keys := load(tool.Request{Tab: "Keys"})
	if keys.Grid.Rows[0].Key != "folder user:" || keys.Grid.Rows[0].Cells[2] != "250" {
		t.Errorf("first folder: %+v", keys.Grid.Rows[0])
	}
	if !slices.ContainsFunc(keys.Grid.Rows, func(r tool.Row) bool { return r.Key == "key lonely:one:key" }) {
		t.Errorf("a folder with one key must be shown as that key:\n%s", cells(keys))
	}
	users := load(tool.Request{Tab: "Keys", Path: []string{"folder user:"}})
	rest := load(tool.Request{Tab: "Keys", Path: []string{"folder user:"}, Offset: 200})
	if len(users.Grid.Rows) != 100 || !users.More || len(rest.Grid.Rows) != 50 || rest.More {
		t.Errorf("paging: %d %v, then %d %v", len(users.Grid.Rows), users.More, len(rest.Grid.Rows), rest.More)
	}
	if n := len(load(tool.Request{Tab: "Keys", Find: "USER:24"}).Grid.Rows); n != 11 { // 24, and 240 to 249
		t.Errorf("found %d keys, want 11", n)
	}

	for name, want := range map[string]string{
		"big:hash": "hash", "big:list": "list, showing 200 of 250 items", "zset": "zset, showing 200 of 250 items",
		"set": "set", "json": "expires in", "huge": "showing the first 100000", "user:1:name": "string, 1 bytes",
	} {
		page := load(tool.Request{Tab: "Keys", Path: []string{"key " + name}})
		if !strings.Contains(page.Note, want) || len(page.Grid.Rows) == 0 && page.Text == "" {
			t.Errorf("%s: note %q, %d rows", name, page.Note, len(page.Grid.Rows))
		}
	}
	if got := load(tool.Request{Tab: "Keys", Path: []string{"key json"}}).Text; !strings.Contains(got, "\n  \"b\": [") {
		t.Errorf("json: %s", got)
	}
	if got := cells(load(tool.Request{Tab: "Databases"})); !strings.HasSuffix(got, "\n3 1 0") {
		t.Errorf("databases: %s", got)
	}
	if after := admin.Do(ctx, "DEBUG", "DIGEST").String(); after != before {
		t.Error("looking changed the data")
	}
}

func TestRefusesToChangeAnything(t *testing.T) {
	admin, dial := startServer(t)
	admin.Set(t.Context(), "a", 1, 0)
	s, _ := open1(t, dial, tool.Login{})
	for _, command := range [][]any{{"DEL", "a"}, {"set", "a", 2}, {"FLUSHALL"}, {"KEYS", "*"}, {"MONITOR"}, {"XREADGROUP"}, {"CLIENT", "KILL", "x"}, {"SLOWLOG", "RESET"}, {"CONFIG", "SET", "a", "b"}} {
		if err := s.client.Do(t.Context(), command...).Err(); err == nil || !strings.Contains(err.Error(), "only reads") {
			t.Errorf("%v: %v", command, err)
		}
		p := s.client.Pipeline()
		p.Do(t.Context(), command...)
		if _, err := p.Exec(t.Context()); err == nil || !strings.Contains(err.Error(), "only reads") {
			t.Errorf("%v in a pipeline: %v", command, err)
		}
	}
	if got := admin.Get(t.Context(), "a").Val(); got != "1" {
		t.Errorf("a is %q", got)
	}
}

// Many keys: the first answer comes quickly, and the rest follows.
func TestScansInSteps(t *testing.T) {
	admin, dial := startServer(t, "--enable-debug-command", "yes")
	if err := admin.Do(t.Context(), "DEBUG", "POPULATE", 1_500_000, "item", 1).Err(); err != nil {
		t.Skip(err)
	}
	_, load := open1(t, dial, tool.Login{})
	start := time.Now()
	page := load(tool.Request{Tab: "Keys"})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the first page took %v", took)
	}
	for i := 0; page.Refresh == scanning && i < 100; i++ {
		page = load(tool.Request{Tab: "Keys"})
	}
	if !strings.Contains(page.Note, "the first 200") {
		t.Errorf("note: %s", page.Note)
	}
}
