package app

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// changeCluster remembers what was really done.
type changeCluster struct {
	deskCluster
	done *[]string
	fail *error
}

func (changeCluster) Preview(_ context.Context, c kubernetes.Change) (kubernetes.Preview, error) {
	if c.Delete {
		return kubernetes.Preview{Warnings: []string{"a new one will start"}}, nil
	}
	return kubernetes.Preview{Diff: []string{"--- ", "+++ ", "@@ -1 +1 @@", "-  replicas: 2", "+  replicas: 5"}, Warnings: []string{"Helm manages this"}}, nil
}
func (c changeCluster) Apply(_ context.Context, change kubernetes.Change, _ kubernetes.Preview) error {
	if *c.fail != nil {
		return *c.fail
	}
	*c.done = append(*c.done, change.Title)
	return nil
}
func (changeCluster) Images(context.Context, kubernetes.Resource, string, string) ([][2]string, error) {
	return [][2]string{{"app", "web:1"}, {"side", "proxy:1"}}, nil
}
func (changeCluster) Editable(context.Context, kubernetes.Resource, string, string) (string, error) {
	return "spec:\n  replicas: 2\n", nil
}
func (changeCluster) RollBack(_ context.Context, _, name string, n int) (kubernetes.Change, error) {
	return kubernetes.Change{Title: "Go back " + name}, nil
}
func (changeCluster) Containers(context.Context, string, string) ([]string, error) {
	return []string{"app"}, nil
}
func (changeCluster) Ports(context.Context, string, string) ([]kubernetes.Port, error) {
	return []kubernetes.Port{{Name: "http", Number: 80}}, nil
}
func (changeCluster) DialPod(context.Context, string, string, int) (net.Conn, error) {
	ours, theirs := net.Pipe()
	go func() { io.WriteString(theirs, "hello"); theirs.Close() }()
	return ours, nil
}

func changeScreen(t *testing.T, place int) (Model, *[]string, *error) {
	t.Helper()
	c := changeCluster{done: &[]string{}, fail: new(error)}
	m := send(New(t.Context(), c, Options{Cluster: "test"}), tea.WindowSizeMsg{Width: 120, Height: 30})
	m = send(m, podsLoaded{pods: shop(), at: time.Now()})
	return run(m, m.goToForTest(place)), c.done, c.fail
}

func typeText(m Model, text string) Model {
	for _, r := range text {
		m = pressAll(m, string(r))
	}
	return m
}

func TestScaleNeedsY(t *testing.T) {
	m, done, fail := changeScreen(t, 2) // Deployments
	m = pressAll(m, "a")
	want(t, m, "Restart", "Scale", "Change image", "Go back to an old version", "Edit as YAML")
	m = pressAll(typeText(m, "scale"), "enter")
	want(t, m, "How many copies?")
	m = pressAll(m, "x", "enter")
	want(t, m, "type a number")
	m = pressAll(m, "backspace", "5", "enter")
	want(t, m, "replicas: 5", "Helm manages this", "yes, do it", "kubectl scale deployment/deployments-a -n shop --replicas=5")

	for _, key := range []string{"enter", "down", "x"} { // only y may do it
		m = pressAll(m, key)
	}
	if len(*done) != 0 {
		t.Fatalf("done without y: %q", *done)
	}
	*fail = errors.New("somebody changed this")
	failed := pressAll(m, "y")
	want(t, failed, "somebody changed this", "Nothing was changed")
	if failed = pressAll(failed, "y"); len(*done) != 0 {
		t.Error("y after a failure must not try again without a new preview")
	}
	m, done, _ = changeScreen(t, 2)
	m = pressAll(pressAll(pressAll(typeText(pressAll(m, "a"), "scale"), "enter"), "5"), "enter")
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	next, second := next.(Model).Update(tea.KeyPressMsg{Code: 'y', Text: "y"}) // pressed twice, quickly
	m = run(run(next.(Model), second), cmd)
	if len(*done) != 1 {
		t.Errorf("done %d times", len(*done))
	}
	want(t, m, "done: Scale to 5")
}

func TestOtherActions(t *testing.T) {
	m, done, _ := changeScreen(t, 2)
	m = pressAll(typeText(pressAll(m, "a"), "image"), "enter")
	want(t, m, "Which container?", "proxy:1")
	m = pressAll(m, "down", "enter")
	want(t, m, "New image", "proxy:1")
	m = pressAll(m, "2", "enter", "y")
	m = pressAll(typeText(pressAll(m, "a"), "old"), "enter")
	want(t, m, "revision 1")
	if strings.Contains(text(m), "revision 2") {
		t.Error("offers to go back to the current version")
	}
	m = pressAll(m, "enter", "y")
	if got := strings.Join(*done, "|"); got != "Change the image of deployment/deployments-a|Go back deployments-a" {
		t.Errorf("done: %s", got)
	}

	m, done, _ = changeScreen(t, podsPlace)
	m = pressAll(typeText(pressAll(m, "a"), "delete"), "enter")
	want(t, m, "a new one will start", "kubectl delete pod/")
	pressAll(m, "esc")
	if len(*done) != 0 {
		t.Error("esc must cancel")
	}
	for i, r := range kubernetes.Resources {
		if r.Name == kubernetes.Secrets.Name {
			m, _, _ = changeScreen(t, i+1)
			want(t, pressAll(m, "a"), "nothing to do here")
		}
	}
}

func TestEditor(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "perl -pi -e s/2/3/") // an editor with options, the same on Linux and Mac
	file, err := writeTemporary("spec: 2\n")
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the file: %v", info.Mode())
	}
	if out, err := editor(file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if data, _ := os.ReadFile(file); string(data) != "spec: 3\n" {
		t.Errorf("got %q", data)
	}
	os.Remove(file)

	m, done, _ := changeScreen(t, 2)
	where := target{kubernetes.Deployments, "shop", "web"}
	const before = "spec:\n  replicas: 2\n"
	bad := run(m, m.afterEditor(where, before, "spec: ["))
	want(t, bad, "not correct YAML", "edit again")
	if bad.change.edited != "spec: [" {
		t.Error("lost what you typed")
	}
	good := run(m, m.afterEditor(where, before, "spec:\n  replicas: 5\n"))
	pressAll(good, "y")
	if len(*done) != 1 {
		t.Errorf("done: %q", *done)
	}
	same := run(m, m.afterEditor(where, before, before))
	want(t, same, "nothing changed")
	if left, _ := filepath.Glob(cache + "/uhoh/*"); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

func TestForward(t *testing.T) {
	m, _, _ := changeScreen(t, podsPlace)
	m = pressAll(typeText(pressAll(m, "a"), "forward"), "enter")
	if len(m.forwards) != 1 {
		t.Fatalf("no forward: %s", text(m))
	}
	address := strings.Replace(m.forwards[0].local, "localhost", "127.0.0.1", 1)
	want(t, m, m.forwards[0].local)
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(conn); string(data) != "hello" {
		t.Errorf("got %q", data)
	}
	conn.Close()
	m = pressAll(typeText(pressAll(m, ":"), "stop forw"), "enter")
	time.Sleep(50 * time.Millisecond)
	if _, err := net.Dial("tcp", address); err == nil || len(m.forwards) != 0 {
		t.Error("still forwarding after stop")
	}
}

// You ask for something slow and then move on. It must not pop up later.
func TestLateAnswersDoNotPopUp(t *testing.T) {
	m, _, _ := changeScreen(t, 2)
	m = pressAll(m, "a")
	m = typeText(m, "image")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = pressAll(next.(Model), "down")
	if m = run(m, cmd); m.picker.open {
		t.Error("a late answer opened a box")
	}
}

func TestShellCommand(t *testing.T) {
	got := strings.Join(shellCommand("prod", "shop", "web-1", "app").Args, " ")
	if !strings.HasPrefix(got, "kubectl --context prod exec -it -n shop web-1 -c app -- sh -c ") {
		t.Error(got)
	}
}

func TestAdvice(t *testing.T) {
	const mebi, gibi = 1 << 20, 1 << 30
	for _, tt := range []struct {
		use, asks, limit kubernetes.Amount
		want             string
	}{
		{kubernetes.Amount{CPU: 10, Memory: 95 * mebi}, kubernetes.Amount{CPU: 10, Memory: 50 * mebi}, kubernetes.Amount{Memory: 100 * mebi}, "near memory limit"},
		{kubernetes.Amount{CPU: 10, Memory: mebi}, kubernetes.Amount{CPU: 2000, Memory: mebi}, kubernetes.Amount{}, "asks too much"},
		{kubernetes.Amount{CPU: 10, Memory: mebi}, kubernetes.Amount{}, kubernetes.Amount{}, "asks for nothing"},
		{kubernetes.Amount{CPU: 10, Memory: gibi}, kubernetes.Amount{CPU: 20, Memory: gibi}, kubernetes.Amount{Memory: 2 * gibi}, ""},
	} {
		if got, _, _ := advice(tt.use, tt.asks, tt.limit); !strings.HasPrefix(got, tt.want) || got != "" && tt.want == "" {
			t.Errorf("%+v: %q, want %q", tt, got, tt.want)
		}
	}
}

func TestRightSizingAndOtherResources(t *testing.T) {
	m, _, _ := changeScreen(t, placeOf("Right-sizing"))
	m = run(m, m.restartUsage())
	want(t, m, "Right-sizing", "ADVICE", "cart", "asks for nothing")
	m = send(m, resourcesFound{m.session, []kubernetes.Resource{{Title: "Certificate", Group: "cert-manager.io", Name: "certificates", Singular: "certificate", Path: "/apis/cert-manager.io/v1", Namespaced: true}}})
	m = pressAll(typeText(pressAll(m, ":"), "certif"), "enter")
	want(t, m, "Certificate 2", "certificates-a", "kubectl get certificates -A")
}
