// Package redis shows a Redis or Valkey server. It only reads.
package redis

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"

	"github.com/Mohamedaslam227/uhoh/internal/tool"
)

// allowed is every command we may send. None of them changes data, takes messages
// away from a worker, or blocks the server for long, such as KEYS and MONITOR do.
var allowed = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`hello auth select ping readonly info
		dbsize scan type pttl memory strlen getrange hlen hscan llen lrange scard sscan zcard zrevrange
		xlen xinfo xrevrange json.get`) {
		allowed[name] = true
	}
	// Other parts of these two do change things, such as CLIENT KILL.
	allowed["client setname"], allowed["client list"], allowed["slowlog get"] = true, true, true
}

type onlyReads struct{}

func (onlyReads) DialHook(next redis.DialHook) redis.DialHook { return next }

func (onlyReads) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if err := check(cmd); err != nil {
			return err
		}
		return next(ctx, cmd)
	}
}

func (onlyReads) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if err := check(cmd); err != nil {
				return err
			}
		}
		return next(ctx, cmds)
	}
}

func check(cmd redis.Cmder) error {
	name := strings.ToLower(cmd.Name())
	full := name
	if args := cmd.Args(); len(args) > 1 {
		full += " " + strings.ToLower(fmt.Sprint(args[1]))
	}
	if !allowed[name] && !allowed[full] {
		err := fmt.Errorf("uhoh only reads, so it does not send %s", name)
		cmd.SetErr(err)
		return err
	}
	return nil
}

// Session is a connection to one server.
type Session struct {
	client   *redis.Client
	login    tool.Login
	title    string
	database int
	cluster  bool
	knowsLag bool // Redis 7 and newer count the waiting messages

	mu       sync.Mutex // guards everything below
	commands tool.Rate
	added    map[string]*tool.Rate // new messages, by stream
	handled  map[string]*tool.Rate // by stream and group
	keys     scanner
	streams  scanner
	sizes    measurer
}

// Open connects. A *tool.LoginError means: ask the user.
func Open(ctx context.Context, dial tool.DialFunc, login tool.Login) (*Session, error) {
	database := 0
	if login.Database != "" {
		n, err := strconv.Atoi(login.Database)
		if err != nil || n < 0 {
			return nil, &tool.LoginError{Reason: "a Redis database is a number, such as 0"}
		}
		database = n
	}
	login.Database = strconv.Itoa(database)
	s, err := open(ctx, dial, login, database, nil)
	if errors.Is(err, errNotPlain) {
		// Many servers accept only encrypted connections. We can't check the
		// certificate, because we go to a pod and not to the name in it.
		s, err = open(ctx, dial, login, database, &tls.Config{InsecureSkipVerify: true})
	}
	return s, err
}

var errNotPlain = errors.New("the server closed the connection without an answer")

func open(ctx context.Context, dial tool.DialFunc, login tool.Login, database int, encrypt *tls.Config) (*Session, error) {
	client := redis.NewClient(&redis.Options{
		Addr: "pod", Username: login.User, Password: login.Password, DB: database,
		Dialer: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dial(ctx)
			if err != nil || encrypt == nil {
				return conn, err
			}
			return tls.Client(conn, encrypt), nil
		},
		ClientName: "uhoh", Protocol: 2, DisableIdentity: true,
		PoolSize: 2, MaxRetries: -1, DialTimeout: 15 * time.Second, ReadTimeout: 10 * time.Second,
		ContextTimeoutEnabled:    true,
		MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
	})
	client.AddHook(onlyReads{})

	info, err := client.Info(ctx).Result()
	if err != nil {
		client.Close()
		var answer redis.Error
		var network net.Error
		switch {
		case errors.As(err, &answer):
			return nil, loginError(err)
		case ctx.Err() == nil && encrypt == nil && !errors.As(err, &network):
			return nil, errors.Join(errNotPlain, err)
		}
		return nil, err
	}
	v := parseInfo(info)
	s := &Session{client: client, login: login, database: database, cluster: v["cluster_enabled"] == "1",
		knowsLag: number(v["redis_version"][:max(0, strings.Index(v["redis_version"], "."))]) >= 7,
		added:    map[string]*tool.Rate{}, handled: map[string]*tool.Rate{}}
	s.title = "Redis " + v["redis_version"]
	if version := v["valkey_version"]; version != "" {
		s.title = "Valkey " + version
	}
	return s, nil
}

func loginError(err error) error {
	text := err.Error()
	switch {
	case strings.HasPrefix(text, "NOAUTH"):
		return &tool.LoginError{Reason: "this server needs a password"}
	case strings.HasPrefix(text, "WRONGPASS"), strings.HasPrefix(text, "ERR invalid password"), strings.HasPrefix(text, "ERR AUTH"):
		return &tool.LoginError{Reason: "wrong user or password"}
	case strings.HasPrefix(text, "NOPERM"):
		return &tool.LoginError{Reason: "this user may not read the server's information"}
	case strings.HasPrefix(text, "ERR DB index"):
		return &tool.LoginError{Reason: "this database does not exist"}
	}
	return err
}

func (s *Session) Title() string { return s.title }

func (s *Session) Login() tool.Login { return s.login }

func (s *Session) Tabs() []string {
	return []string{"Overview", "Streams", "Keys", "Biggest keys", "Never expire", "Databases", "Slow log", "Clients"}
}

func (s *Session) Close() { go s.client.Close() }

// parseInfo reads the answer of INFO, which has one name:value on each line.
func parseInfo(info string) map[string]string {
	values := map[string]string{}
	for line := range strings.Lines(info) {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok {
			values[name] = value
		}
	}
	return values
}

// scanner finds keys a little at a time, so it never blocks the server.
type scanner struct {
	cursor   uint64
	found    map[string]bool // SCAN may return a key twice
	names    []string        // of the last complete scan, or of this one so far
	complete bool            // names is a complete list
	running  bool
	full     bool // we stopped, because there are too many
	finished time.Time
}

const (
	scanStep   = 1000                   // keys to look at in one command
	scanBudget = 300 * time.Millisecond // for one page load
	maxNames   = 200_000
	smallScan  = 100_000 // below this, we look again every 30 seconds
)

// scan continues for a short time. Call it again until complete or full.
func (s *Session) scan(ctx context.Context, k *scanner, kind string, fresh bool) error {
	if !k.running {
		old := time.Since(k.finished) > 30*time.Second && len(k.names) < smallScan && !k.full
		if (k.complete || k.full) && !fresh && !old {
			return nil
		}
		k.running, k.cursor, k.found, k.full = true, 0, map[string]bool{}, false
	}
	for start := time.Now(); time.Since(start) < scanBudget; {
		var names []string
		var next uint64
		var err error
		if kind == "" {
			names, next, err = s.client.Scan(ctx, k.cursor, "", scanStep).Result()
		} else {
			names, next, err = s.client.ScanType(ctx, k.cursor, "", scanStep, kind).Result()
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if !k.found[name] {
				k.found[name] = true
				if !k.complete { // otherwise the old list stays until this one is ready
					k.names = append(k.names, name)
				}
			}
		}
		k.cursor = next
		k.full = len(k.found) >= maxNames
		if next == 0 || k.full {
			k.names = k.names[:0:0]
			for name := range k.found {
				k.names = append(k.names, name)
			}
			k.found, k.running, k.complete, k.finished = nil, false, !k.full, time.Now()
			return nil
		}
	}
	return nil
}
