package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
	"github.com/Mohamedaslam227/uhoh/internal/tools/kubernetes"
)

// reportCluster has a secret in every place that a report reads.
type reportCluster struct{ deskCluster }

func (reportCluster) Events(context.Context, string, string) ([]kubernetes.Event, error) {
	return []kubernetes.Event{{Object: "pod/worker", Warning: true, Reason: "Unhealthy", Message: "probe http://u:hunter2@web|x failed\nagain", Count: 7, Last: time.Now()}}, nil
}

func (reportCluster) StreamLogs(ctx context.Context, q kubernetes.LogQuery, out kubernetes.LogOutput) {
	out.Status("", false)
	if q.Previous {
		out.Status("this container has not restarted, so there is no earlier log", true)
		return
	}
	for range 3 {
		out.Line(time.Now(), `level=error msg="login failed password=hunter2 for bob@example.com"`)
	}
	out.Line(time.Now(), "level=info msg=\"```` still inside\"")
	<-ctx.Done()
}

func reportScreen(t *testing.T) Model {
	t.Helper()
	m := send(New(t.Context(), reportCluster{}, Options{Cluster: "test"}), tea.WindowSizeMsg{Width: 120, Height: 200})
	pods := shop()
	for i := range pods {
		pods[i].Containers, pods[i].Restarts = "app", 2
	}
	return run(send(m, podsLoaded{pods: pods, at: time.Now()}), m.goToForTest(podsPlace))
}

func TestReport(t *testing.T) {
	m := reportScreen(t)
	cmd := m.openReport(target{kubernetes.Pods, "shop", "worker"})
	m = deliver(m, cmd)
	want(t, m, "# Incident report: worker", "keeps crashing", "## Timeline", `probe http://u:[hidden]@web\|x failed again (7 times`,
		"| 3 | ERROR |", "login failed password=[hidden] for [hidden]", "## Last lines of app, before the last restart", "has not restarted",
		"`````text", "## To fill in", "hidden, but uhoh can't know every secret")
	if report := m.paper.text; strings.Contains(report, "hunter2") || strings.Contains(report, "bob@") {
		t.Errorf("a secret is in the report:\n%s", report)
	}

	folder := t.TempDir()
	path := filepath.Join(folder, "report.md")
	m = pressAll(m, "S")
	want(t, m, "save to ", "incident-worker-")
	m.paper.path.text = path
	m = pressAll(m, "enter")
	want(t, m, "done: saved to "+path)
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != m.paper.text {
		t.Errorf("the file is not what was shown: %v", err)
	}
	m = pressAll(m, "S")
	m.paper.path.text = path
	m = pressAll(m, "enter")
	want(t, m, "already there", "save to ")
	m = pressAll(m, "esc", "esc")
	if m.paper != nil {
		t.Error("esc did not close it")
	}
}

func TestReportIsIgnoredAfterYouLeft(t *testing.T) {
	m := reportScreen(t)
	cmd := m.openReport(target{kubernetes.Pods, "shop", "worker"})
	m = pressAll(m, "esc")
	if m = deliver(m, cmd); m.paper != nil {
		t.Error("the page came back")
	}
}

func TestReportSaysWhatIsMissing(t *testing.T) {
	f := reportFacts{now: time.Now(), pod: kubernetes.Pod{Name: "web", State: "Running", Ready: "1/1"}, eventsErr: errors.New("forbidden"),
		logs: []reportLog{{container: "app"}, {container: "side", problem: "no permission"}, {container: "ok", lines: []logstore.Line{{Text: "fine"}}}}}
	report := writeReport(f)
	for _, part := range []string{"The events could not be read: forbidden", "It has written nothing.", "no permission", "No errors or warnings in the last 1 line."} {
		if !strings.Contains(report, part) {
			t.Errorf("%q is missing in\n%s", part, report)
		}
	}
}
