package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// changeView shows what a change would do, and waits for y.
type changeView struct {
	seq    int
	title  string
	ask    string // a question, or empty
	input  textInput
	answer func(*Model, string) tea.Cmd

	change  kubernetes.Change
	preview kubernetes.Preview
	ready   bool // the preview is complete, so y works
	busy    bool
	err     error
	top     int

	edited string // what you typed in the editor, so a mistake doesn't lose it
	again  func(*Model, string) tea.Cmd
}

// target is the thing you want to do something with.
type target struct {
	resource        kubernetes.Resource
	namespace, name string
}

type (
	// then continues on the screen after work in the background.
	then struct {
		session, seq int
		do           func(*Model) tea.Cmd
		err          error
		always       bool // even if you pressed a key meanwhile
	}
	previewed struct {
		seq     int
		preview kubernetes.Preview
		err     error
	}
	applied struct {
		seq int
		err error
		// The change is done, but it is not in the history.
		forgotten error
	}
)

// pickAction lists what you can do with the chosen item.
func (m *Model) pickAction() {
	t, ok := m.chosen()
	if !ok {
		return
	}
	var all []choice
	add := func(name string, do func(*Model) tea.Cmd) { all = append(all, choice{"action", name, do}) }
	r := t.resource
	now := func(change kubernetes.Change) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd { return m.previewChange(change) }
	}
	if r.Name == kubernetes.Pods.Name {
		add("Logs", func(m *Model) tea.Cmd { return m.openLogs(t.namespace, t.name) })
		add("Incident report: events, last change and logs in one file", func(m *Model) tea.Cmd { return m.openReport(t) })
		if !m.opts.ReadOnly { // in a shell, you can change anything
			add("Open a shell in it", func(m *Model) tea.Cmd { return m.pickShell(t) })
		}
		add("Forward a port to this computer", func(m *Model) tea.Cmd { return m.pickPort(t) })
		if !m.opts.ReadOnly {
			add("Delete it", now(kubernetes.Delete(r, t.namespace, t.name)))
		}
	}
	if m.opts.ReadOnly {
		if len(all) == 0 {
			m.notice = "uhoh is read-only, so there is nothing to do here with " + r.Title
			return
		}
		m.openPicker(r.Singular+"/"+t.name+", read-only", all)
		return
	}
	if r.CanRestart() {
		add("Restart", now(kubernetes.Restart(r, t.namespace, t.name, time.Now())))
	}
	if r.CanScale() {
		add("Scale", func(m *Model) tea.Cmd { return m.askCopies(t) })
	}
	if r.CanRestart() {
		add("Change image", func(m *Model) tea.Cmd { return m.pickImage(t) })
	}
	if r.Name == kubernetes.Deployments.Name && r.CanRestart() {
		add("Go back to an old version", func(m *Model) tea.Cmd { return m.pickRevision(t) })
	}
	if r.CanEdit() {
		add("Edit as YAML", func(m *Model) tea.Cmd { return m.editYAML(t) })
	}
	if len(all) == 0 {
		m.notice = "there is nothing to do here with " + r.Title
		return
	}
	m.openPicker(r.Singular+"/"+t.name, all)
}

// later does work in the background, and then continues on the screen.
func (m *Model) later(words string, work func(ctx context.Context) (func(*Model) tea.Cmd, error)) tea.Cmd {
	m.laterSeq++
	m.notice = words
	session, seq, parent := m.session, m.laterSeq, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, loadTimeout)
		defer cancel()
		do, err := work(ctx)
		return then{session: session, seq: seq, do: do, err: err}
	}
}

func (m *Model) openChange(v changeView) *changeView {
	m.changeSeq++
	v.seq = m.changeSeq
	m.change = &v
	return &v
}

func (m *Model) askCopies(t target) tea.Cmd {
	m.openChange(changeView{title: "Scale " + t.resource.Singular + "/" + t.name, ask: "How many copies?", answer: func(m *Model, text string) tea.Cmd {
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || n > 10_000 {
			m.notice = "type a number, such as 3"
			return nil
		}
		return m.previewChange(kubernetes.Scale(t.resource, t.namespace, t.name, n))
	}})
	return nil
}

func (m *Model) pickImage(t target) tea.Cmd {
	source := m.source
	return m.later("reading the images…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
		images, err := source.Images(ctx, t.resource, t.namespace, t.name)
		if err != nil {
			return nil, err
		}
		if len(images) == 0 {
			return nil, errors.New("this has no containers")
		}
		return func(m *Model) tea.Cmd {
			ask := func(container, image string) func(*Model) tea.Cmd {
				return func(m *Model) tea.Cmd {
					m.openChange(changeView{title: "Change the image of " + container, ask: "New image", input: textInput{image}, answer: func(m *Model, text string) tea.Cmd {
						if text == "" || strings.ContainsAny(text, " \t") {
							m.notice = "type an image, such as shop/web:1.2"
							return nil
						}
						return m.previewChange(kubernetes.SetImage(t.resource, t.namespace, t.name, container, text))
					}})
					return nil
				}
			}
			if len(images) == 1 {
				return ask(images[0][0], images[0][1])(m)
			}
			var all []choice
			for _, image := range images {
				all = append(all, choice{"container", image[0] + "  " + image[1], ask(image[0], image[1])})
			}
			m.openPicker("Which container?", all)
			return nil
		}, nil
	})
}

func (m *Model) pickRevision(t target) tea.Cmd {
	source := m.source
	return m.later("reading the old versions…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
		history, err := source.DeploymentHistory(ctx, t.namespace, t.name)
		if err != nil {
			return nil, err
		}
		var all []choice
		for _, r := range history {
			if r.Current {
				continue
			}
			name := fmt.Sprintf("revision %d  %s ago  %s", r.Number, kubernetes.Age(r.When, time.Now()), r.What)
			all = append(all, choice{"version", name, func(m *Model) tea.Cmd {
				return m.later("reading revision "+fmt.Sprint(r.Number)+"…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
					change, err := source.RollBack(ctx, t.namespace, t.name, r.Number)
					return func(m *Model) tea.Cmd { return m.previewChange(change) }, err
				})
			}})
		}
		if len(all) == 0 {
			return nil, errors.New("Kubernetes kept no old version")
		}
		return func(m *Model) tea.Cmd { m.openPicker("Go back to which version?", all); return nil }, nil
	})
}

func (m *Model) previewChange(change kubernetes.Change) tea.Cmd {
	old := m.change
	v := m.openChange(changeView{title: change.Title, change: change, busy: true})
	if old != nil {
		v.edited, v.again = old.edited, old.again
	}
	source, ctx, seq := m.source, m.ctx, v.seq
	return func() tea.Msg {
		p, err := source.Preview(ctx, change)
		return previewed{seq, p, err}
	}
}

// editYAML opens your own editor. The screen comes back when you close it.
func (m *Model) editYAML(t target) tea.Cmd {
	source := m.source
	return m.later("reading "+t.name+"…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
		text, err := source.Editable(ctx, t.resource, t.namespace, t.name)
		return func(m *Model) tea.Cmd { return m.runEditor(t, text, text) }, err
	})
}

func (m *Model) runEditor(t target, before, text string) tea.Cmd {
	file, err := writeTemporary(text)
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	session := m.session
	return tea.ExecProcess(editor(file), func(err error) tea.Msg {
		defer os.Remove(file)
		if err != nil {
			return then{session: session, err: fmt.Errorf("the editor failed: %w", err), always: true}
		}
		data, err := os.ReadFile(file)
		return then{session: session, do: func(m *Model) tea.Cmd { return m.afterEditor(t, before, string(data)) }, err: err, always: true}
	})
}

func (m *Model) afterEditor(t target, before, text string) tea.Cmd {
	change, err := kubernetes.Edited(t.resource, t.namespace, t.name, before, text)
	if errors.Is(err, kubernetes.ErrNoChange) {
		m.change = nil
		m.notice = "nothing changed"
		return nil
	}
	again := func(m *Model, edited string) tea.Cmd { return m.runEditor(t, before, edited) }
	m.openChange(changeView{title: "Edit " + t.resource.Singular + "/" + t.name, err: err, edited: text, again: again})
	if err != nil {
		return nil
	}
	return m.previewChange(change)
}

func writeTemporary(text string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "uhoh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "edit-*.yaml") // only this user can read it
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// editor uses the program you chose for git and other tools.
func editor(file string) *exec.Cmd {
	program := "vi"
	for _, name := range []string{"EDITOR", "VISUAL"} {
		if value := os.Getenv(name); value != "" {
			program = value
		}
	}
	// Through a shell, because it can have options, such as "code --wait".
	return exec.Command("sh", "-c", program+` "$1"`, "editor", file)
}

func (m *Model) updateChange(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case then:
		if msg.session != m.session || msg.seq != m.laterSeq && !msg.always {
			return nil
		}
		m.notice = ""
		if msg.err != nil {
			m.notice = oneLine(msg.err.Error())
			return nil
		}
		return msg.do(m)
	case previewed:
		if v := m.change; v != nil && msg.seq == v.seq {
			v.busy, v.err, v.preview = false, msg.err, msg.preview
			v.ready = msg.err == nil && (v.change.Delete || len(msg.preview.Diff) > 0)
		}
	case applied:
		v := m.change
		if v == nil || msg.seq != v.seq {
			if msg.err != nil { // you left, but you must still hear about it
				m.notice = "FAILED: " + oneLine(msg.err.Error())
			}
			return nil
		}
		v.busy = false
		if v.err = msg.err; msg.err != nil {
			return nil
		}
		m.change = nil
		m.notice = "done: " + v.title
		if msg.forgotten != nil {
			m.notice += ", but the history was not written: " + oneLine(msg.forgotten.Error())
		}
		if m.layoutNow().tables && !m.desk.isLive() {
			return m.refreshNow()
		}
	}
	return nil
}

func (m *Model) handleChangeKey(msg tea.KeyPressMsg) tea.Cmd {
	v, key := m.change, msg.String()
	if key == "esc" {
		m.change = nil
		return nil
	}
	if v.ask != "" {
		if key == "enter" {
			return v.answer(m, strings.TrimSpace(v.input.text))
		}
		v.input.key(msg)
		return nil
	}
	last := max(0, len(m.changeLines())-m.bodyRows())
	switch key {
	case "q":
		if !v.busy {
			return tea.Quit
		}
	case "y":
		if !v.ready || v.busy {
			return nil
		}
		v.busy, v.ready = true, false // a second y must not do it twice
		source, ctx, seq, change, preview := m.source, m.ctx, v.seq, v.change, v.preview
		remember := m.remember(change.Namespace, change.Title, change.Command)
		return func() tea.Msg {
			err := source.Apply(ctx, change, preview)
			return applied{seq, err, remember(err != nil)}
		}
	case "e":
		if v.again != nil && !v.busy {
			return v.again(m, v.edited)
		}
	case "up", "k":
		v.top = max(0, v.top-1)
	case "down", "j":
		v.top = min(last, v.top+1)
	case "pgup":
		v.top = max(0, v.top-m.bodyRows())
	case "pgdown":
		v.top = min(last, v.top+m.bodyRows())
	}
	return nil
}

func (m Model) drawChange() string {
	t, v := m.theme, m.change
	right := " " + t.muted.Render("cluster ") + t.strong.Render(shortName(m.opts.Cluster)) + "  "
	where := ""
	if v.change.Namespace != "" {
		where = t.muted.Render("   in " + v.change.Namespace)
	}
	head := "  " + t.badge.Render(" change ") + "  " + t.strong.Render(oneLine(v.title)) + where
	lines := []string{fit(head, m.width-ansi.StringWidth(right)) + right, "", t.muted.Render(strings.Repeat("─", m.width))}
	body := m.changeLines()
	body = body[min(v.top, len(body)):]
	for i := range m.bodyRows() {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, m.commandLine(), m.keysLine())
	lines = lines[:min(len(lines), m.height)]
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	return strings.Join(lines, "\n")
}

func (m Model) changeLines() []string {
	t, v := m.theme, m.change
	wrap := func(sign, text string) []string {
		var lines []string
		for _, line := range strings.Split(ansi.Wrap(sign+text, max(1, m.width-4), ""), "\n") {
			lines = append(lines, "  "+oneLine(line))
		}
		return lines
	}
	switch {
	case v.ask != "":
		return []string{"", "  " + t.muted.Render(v.ask), "  " + t.key.Render(oneLine(v.input.text)+"▏")}
	case v.err != nil:
		return append(append([]string{""}, wrap("✗ ", v.err.Error())...), "", "  "+t.muted.Render("Nothing was changed."))
	case v.busy && v.preview.Diff == nil && !v.change.Delete:
		return []string{"", "  " + t.muted.Render("Asking the cluster what this would do…")}
	}
	lines := []string{""}
	for _, w := range v.preview.Warnings {
		for _, line := range wrap("▲ ", w) {
			lines = append(lines, t.health[warning].Render(line))
		}
	}
	if len(v.preview.Warnings) > 0 {
		lines = append(lines, "")
	}
	switch {
	case v.busy:
		return append(lines, "  "+t.muted.Render("Working…"))
	case v.change.Delete:
		return append(lines, "  "+t.health[broken].Render("- "+v.change.Resource.Singular+" "+v.change.Name))
	case len(v.preview.Diff) == 0:
		return append(lines, "  This changes nothing. It is already like that.")
	}
	for _, line := range v.preview.Diff {
		style := t.muted
		switch {
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"):
			continue
		case strings.HasPrefix(line, "@@"):
			line = "┈┈┈"
		case strings.HasPrefix(line, "+"):
			style = t.health[healthy]
		case strings.HasPrefix(line, "-"):
			style = t.health[broken]
		}
		lines = append(lines, "  "+style.Render(strings.TrimRight(oneLine(line), " ")))
	}
	return lines
}

func (m Model) changeKeys() [][2]string {
	v := m.change
	switch {
	case v.ask != "":
		return [][2]string{{"enter", "show what it would do"}, {"esc", "cancel"}}
	case v.busy:
		return [][2]string{{"esc", "back"}}
	}
	var keys [][2]string
	if v.ready {
		keys = append(keys, [2]string{"y", "yes, do it"}, [2]string{"↑↓", "scroll"})
	}
	if v.again != nil {
		keys = append(keys, [2]string{"e", "edit again"})
	}
	return append(keys, [2]string{"esc", "cancel"})
}

// pickShell opens a shell with kubectl, which handles the terminal well.
func (m *Model) pickShell(t target) tea.Cmd {
	source, cluster := m.source, m.opts.Cluster
	return m.later("reading the containers…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
		if _, err := exec.LookPath("kubectl"); err != nil {
			return nil, errors.New("a shell needs kubectl on this computer")
		}
		containers, err := source.Containers(ctx, t.namespace, t.name)
		if err != nil {
			return nil, err
		}
		open := func(container string) func(*Model) tea.Cmd {
			return func(m *Model) tea.Cmd {
				remember := m.remember(t.namespace, "Open a shell in pod/"+t.name, "kubectl exec -it "+t.name+" -n "+t.namespace+" -c "+container+" -- sh")
				return tea.Batch(func() tea.Msg {
					if err := remember(false); err != nil {
						return notice("the history was not written: " + oneLine(err.Error()))
					}
					return nil
				}, tea.ExecProcess(shellCommand(cluster, t.namespace, t.name, container), func(err error) tea.Msg {
					var exit *exec.ExitError
					if err == nil || errors.As(err, &exit) && exit.ExitCode() != 1 && exit.ExitCode() < 126 {
						return nil // a shell ends with the code of your last command
					}
					return notice("the shell ended with an error. Small images often have no shell inside")
				}))
			}
		}
		return func(m *Model) tea.Cmd {
			if len(containers) == 1 {
				return open(containers[0])(m)
			}
			var all []choice
			for _, name := range containers {
				all = append(all, choice{"container", name, open(name)})
			}
			m.openPicker("Which container?", all)
			return nil
		}, nil
	})
}

func shellCommand(cluster, namespace, pod, container string) *exec.Cmd {
	return exec.Command("kubectl", "--context", cluster, "exec", "-it", "-n", namespace, pod, "-c", container, "--",
		"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh")
}
