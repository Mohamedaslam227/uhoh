package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// forward makes a port in a pod available on this computer, until you quit, stop
// it, or switch cluster.
type forward struct {
	local, what string // such as "localhost:8080" and "web-1:80"
	stop        context.CancelFunc
}

func (m *Model) pickPort(t target) tea.Cmd {
	source := m.source
	return m.later("reading the ports…", func(ctx context.Context) (func(*Model) tea.Cmd, error) {
		ports, err := source.Ports(ctx, t.namespace, t.name)
		if err != nil {
			return nil, err
		}
		if len(ports) == 0 {
			return nil, errors.New("this pod does not say which ports it uses")
		}
		return func(m *Model) tea.Cmd {
			if len(ports) == 1 {
				m.startForward(t, ports[0])
				return nil
			}
			var all []choice
			for _, p := range ports {
				all = append(all, choice{"port", fmt.Sprintf("%d  %s", p.Number, p.Name), func(m *Model) tea.Cmd { m.startForward(t, p); return nil }})
			}
			m.openPicker("Which port?", all)
			return nil
		}, nil
	})
}

func (m *Model) startForward(t target, port kubernetes.Port) {
	// Only this computer can connect, not others on your network.
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port.Number))
	if err != nil { // taken, or a low number that needs admin rights
		if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			m.notice = "could not open a port: " + err.Error()
			return
		}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	f := &forward{fmt.Sprintf("localhost:%d", listener.Addr().(*net.TCPAddr).Port), fmt.Sprintf("%s:%d", t.name, port.Number), cancel}
	m.forwards = append(m.forwards, f)
	m.notice = f.local + " now goes to " + f.what + ", until you quit or stop it with :"

	source := m.source
	context.AfterFunc(ctx, func() { listener.Close() })
	go func() {
		for {
			outside, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer outside.Close()
				inside, err := source.DialPod(ctx, t.namespace, t.name, port.Number)
				if err != nil {
					return
				}
				defer inside.Close()
				join(ctx, outside, inside)
			}()
		}
	}()
}

// join copies in both directions until one side ends.
func join(ctx context.Context, a, b net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { io.Copy(a, b); cancel() }()
	go func() { io.Copy(b, a); cancel() }()
	<-ctx.Done()
}

func (m *Model) forwardChoices() []choice {
	var all []choice
	for _, f := range m.forwards {
		all = append(all, choice{"action", "Stop forwarding " + f.local + " → " + f.what, func(m *Model) tea.Cmd {
			f.stop()
			m.forwards = slices.DeleteFunc(slices.Clone(m.forwards), func(other *forward) bool { return other == f })
			m.notice = "stopped " + f.local
			return nil
		}})
	}
	return all
}
