package kubernetes

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
)

// Event is something Kubernetes reported. It keeps them for about an hour.
type Event struct {
	Namespace, Object string // Object is such as "pod/checkout-7f9c"
	Warning           bool
	Reason, Message   string
	Count             int
	Last              time.Time
}

// Events returns what Kubernetes reported, newest first. An empty name means
// about everything in the namespace.
func (c *Cluster) Events(ctx context.Context, namespace, name string) ([]Event, error) {
	if name == "" {
		return c.events(ctx, namespace, "")
	}
	return c.events(ctx, namespace, fields.OneTermEqualSelector("involvedObject.name", name).String())
}

// Warnings returns only the events that report a problem, newest first.
func (c *Cluster) Warnings(ctx context.Context, namespace string) ([]Event, error) {
	return c.events(ctx, namespace, fields.OneTermEqualSelector("type", corev1.EventTypeWarning).String())
}

func (c *Cluster) events(ctx context.Context, namespace, selector string) ([]Event, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	opts := metav1.ListOptions{Limit: pageSize, FieldSelector: selector}
	var events []Event
	for {
		list, err := c.client.CoreV1().Events(namespace).List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("list events: %w", err)
		}
		for i := range list.Items {
			events = append(events, eventFrom(&list.Items[i]))
		}
		if opts.Continue = list.Continue; opts.Continue == "" {
			break
		}
	}
	slices.SortStableFunc(events, func(a, b Event) int { return b.Last.Compare(a.Last) })
	return events, nil
}

func eventFrom(e *corev1.Event) Event {
	// Different parts of Kubernetes fill in different time fields.
	last, count := e.CreationTimestamp.Time, max(1, int(e.Count))
	for _, t := range []time.Time{e.LastTimestamp.Time, e.EventTime.Time} {
		if t.After(last) {
			last = t
		}
	}
	if e.Series != nil {
		count = max(count, int(e.Series.Count))
		if e.Series.LastObservedTime.After(last) {
			last = e.Series.LastObservedTime.Time
		}
	}
	return Event{
		Namespace: e.Namespace,
		Object:    strings.ToLower(e.InvolvedObject.Kind) + "/" + e.InvolvedObject.Name,
		Warning:   e.Type == corev1.EventTypeWarning,
		Reason:    e.Reason,
		Message:   clean(e.Message),
		Count:     count,
		Last:      last,
	}
}

// clean makes text from the cluster safe to print on one line. Without this, a
// message could contain codes that take control of the terminal.
func clean(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func eventTable(events []Event) Table {
	t := Table{Columns: []Column{{Name: "Last seen"}, {Name: "Type"}, {Name: "Reason"}, {Name: "Object"}, {Name: "Times"}, {Name: "Message"}}}
	for _, e := range events {
		kind := "Normal"
		if e.Warning {
			kind = "Warning"
		}
		t.Rows = append(t.Rows, Row{
			Namespace: e.Namespace, Name: e.Object, Created: e.Last,
			Cells: []string{Age(e.Last, time.Now()), kind, e.Reason, e.Object, fmt.Sprint(e.Count), e.Message},
		})
	}
	return t
}

// Revision is one version of a Deployment or a Helm release.
type Revision struct {
	Number  int
	When    time.Time
	What    string // the images, or the Helm status
	Current bool
}

const revisionNote = "deployment.kubernetes.io/revision"

// versions returns a Deployment and the ReplicaSets that belong to it.
func (c *Cluster) versions(ctx context.Context, namespace, name string) (*appsv1.Deployment, []appsv1.ReplicaSet, error) {
	deployment, err := c.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("get deployment %s: %w", name, err)
	}
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil {
		return nil, nil, fmt.Errorf("read deployment %s: %w", name, err)
	}
	sets, err := c.client.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, nil, fmt.Errorf("list versions of %s: %w", name, err)
	}
	mine := slices.DeleteFunc(sets.Items, func(set appsv1.ReplicaSet) bool { return !metav1.IsControlledBy(&set, deployment) })
	return deployment, mine, nil
}

// DeploymentHistory reads the old ReplicaSets that Kubernetes keeps, newest first.
func (c *Cluster) DeploymentHistory(ctx context.Context, namespace, name string) ([]Revision, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	deployment, sets, err := c.versions(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	var history []Revision
	for i := range sets {
		set := &sets[i]
		var images []string
		for _, container := range set.Spec.Template.Spec.Containers {
			images = append(images, container.Image)
		}
		number, _ := strconv.Atoi(set.Annotations[revisionNote])
		history = append(history, Revision{
			Number:  number,
			When:    set.CreationTimestamp.Time,
			What:    strings.Join(images, ", "),
			Current: set.Annotations[revisionNote] == deployment.Annotations[revisionNote],
		})
	}
	slices.SortFunc(history, func(a, b Revision) int { return cmp.Compare(b.Number, a.Number) })
	return history, nil
}

// Helm stores each revision in a Secret and repeats the important parts in its
// labels. We read only the labels, so the values inside are never downloaded.
func (c *Cluster) helmRevisions(ctx context.Context, namespace, name string) (map[string][]Row, error) {
	labels := "owner=helm"
	if name != "" {
		labels += ",name=" + name
	}
	table, err := c.list(ctx, Secrets, namespace, labels)
	if err != nil {
		return nil, fmt.Errorf("read Helm releases: %w", err)
	}
	releases := map[string][]Row{}
	for _, row := range table.Rows {
		key := row.Namespace + "/" + row.Labels["name"]
		releases[key] = append(releases[key], row)
	}
	for _, rows := range releases {
		slices.SortFunc(rows, func(a, b Row) int { return cmp.Compare(helmNumber(b), helmNumber(a)) })
	}
	return releases, nil
}

func helmNumber(row Row) int {
	n, _ := strconv.Atoi(row.Labels["version"])
	return n
}

func (c *Cluster) helmReleases(ctx context.Context, namespace string) (Table, error) {
	releases, err := c.helmRevisions(ctx, namespace, "")
	if err != nil {
		return Table{}, err
	}
	t := Table{Columns: []Column{{Name: "Name"}, {Name: "Revision"}, {Name: "Status"}, {Name: "Updated"}, {Name: "Kept revisions"}}}
	for _, rows := range releases {
		latest := rows[0]
		t.Rows = append(t.Rows, Row{
			Namespace: latest.Namespace, Name: latest.Labels["name"], Created: latest.Created,
			Cells: []string{latest.Labels["name"], latest.Labels["version"], latest.Labels["status"],
				Age(latest.Created, time.Now()) + " ago", fmt.Sprint(len(rows))},
		})
	}
	slices.SortFunc(t.Rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	return t, nil
}

// HelmHistory returns the revisions of one release, newest first.
func (c *Cluster) HelmHistory(ctx context.Context, namespace, name string) ([]Revision, error) {
	releases, err := c.helmRevisions(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	var history []Revision
	for _, row := range releases[namespace+"/"+name] {
		status := row.Labels["status"]
		history = append(history, Revision{Number: helmNumber(row), When: row.Created, What: status, Current: status == "deployed"})
	}
	return history, nil
}

// Age is how old something is, in its biggest unit.
func Age(from, now time.Time) string {
	if from.IsZero() {
		return "unknown"
	}
	d := now.Sub(from)
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	}
}
