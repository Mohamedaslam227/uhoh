package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// LogOutput receives what a log stream produces.
type LogOutput struct {
	Line   func(when time.Time, text string)
	Status func(text string, problem bool) // "" means everything is fine
}

// Containers lists the containers of a pod. The first is the one kubectl shows.
func (c *Cluster) Containers(ctx context.Context, namespace, pod string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	p, err := c.client.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get pod %s: %w", pod, err)
	}
	return containersOf(p), nil
}

func containersOf(p *corev1.Pod) []string {
	var names []string
	favourite := p.Annotations["kubectl.kubernetes.io/default-container"]
	for _, container := range slices.Concat(p.Spec.Containers, p.Spec.InitContainers) {
		if container.Name == favourite {
			names = append([]string{container.Name}, names...)
		} else {
			names = append(names, container.Name)
		}
	}
	return names
}

// LogQuery says which log to read.
type LogQuery struct {
	Namespace, Pod, Container string
	Tail                      int  // how many old lines come first, or less than 0 for all
	Previous                  bool // the log from before the container's last restart
}

// StreamLogs sends the last lines and then every new one, until ctx is cancelled.
// When the container restarts or the network fails, it connects again.
func (c *Cluster) StreamLogs(ctx context.Context, q LogQuery, out LogOutput) {
	var last time.Time // the time of the newest line we have
	wait := minWait

	for ctx.Err() == nil {
		before := last
		err := c.streamOnce(ctx, q, &last, out)
		if ctx.Err() != nil {
			return
		}
		if last.After(before) {
			wait = minWait // it worked, so this is a new problem
		}

		switch {
		case apierrors.IsNotFound(err):
			out.Status("this pod no longer exists", true)
			return
		case q.Previous && apierrors.IsBadRequest(err):
			out.Status("this container has not restarted, so there is no earlier log", true)
			return
		case q.Previous && err == nil:
			out.Status("from before the last restart", false)
			return
		case err != nil:
			out.Status(clean(shortReason(err)), true)
		default:
			// The stream ended normally, so the container stopped.
			if c.isDone(ctx, q.Namespace, q.Pod) {
				out.Status("the pod has finished, so there are no new lines", false)
				return
			}
			out.Status("the container stopped, waiting for it to start again", true)
		}

		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		wait = min(wait*2, 10*time.Second)
	}
}

// shortReason removes the long start of messages such as "container "x" in pod
// "y" is waiting to start: CrashLoopBackOff".
func shortReason(err error) string {
	var status apierrors.APIStatus
	if errors.As(err, &status) {
		if _, reason, ok := strings.Cut(status.Status().Message, "is waiting to start: "); ok {
			return "the container is waiting to start: " + reason
		}
	}
	if strings.Contains(err.Error(), "http2: client connection lost") {
		return "lost the connection to the cluster, connecting again"
	}
	return err.Error()
}

func (c *Cluster) isDone(ctx context.Context, namespace, pod string) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	p, err := c.client.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	return err == nil && (p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed)
}

// streamOnce follows the log until the connection ends.
func (c *Cluster) streamOnce(ctx context.Context, q LogQuery, last *time.Time, out LogOutput) error {
	options := &corev1.PodLogOptions{
		Container:  q.Container,
		Follow:     !q.Previous,
		Previous:   q.Previous,
		Timestamps: true, // so we know where to continue after a break
	}
	if !last.IsZero() {
		options.SinceTime = &metav1.Time{Time: *last}
	} else if q.Tail >= 0 {
		options.TailLines = ptr.To(int64(q.Tail))
	}

	stream, err := c.client.CoreV1().Pods(q.Namespace).GetLogs(q.Pod, options).Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()
	out.Status("", false)

	// Kubernetes counts in whole seconds here, so it repeats a few lines.
	resumeAfter := *last
	return readLines(stream, func(line string) {
		stamp, text, _ := strings.Cut(line, " ")
		when, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			when, text = time.Now(), line // a message without a time
		} else if !when.After(resumeAfter) {
			return // we have this one
		}
		if when.After(*last) {
			*last = when
		}
		out.Line(when, cleanLog(text))
	})
}

// cleanLog makes a log line safe to print. It removes colours and codes that
// could take control of the terminal, and keeps the spaces.
func cleanLog(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(ansi.Strip(s), "?"), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
