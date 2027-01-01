package kubernetes

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RolloutColumn says how far a new version is, such as "updating 1/3".
const RolloutColumn = "Rollout"

// StuckRollout starts the words of a rollout that Kubernetes gave up on.
const StuckRollout = "stuck"

// Rollout is how far a new version is.
type Rollout struct {
	State   string // such as "done", "updating 1/3" or "stuck at 1/3"
	Problem string // what Kubernetes says about it, if it is stuck
}

func (c *Cluster) withRollouts(ctx context.Context, r Resource, namespace string) (Table, error) {
	var (
		wait     sync.WaitGroup
		table    Table
		rollouts map[string]Rollout
		err      error
	)
	wait.Go(func() { table, err = c.list(ctx, r, namespace, "") })
	wait.Go(func() { rollouts, _ = c.rollouts(ctx, r, namespace) }) // without them, the table says "?"
	wait.Wait()
	if err != nil {
		return Table{}, err
	}
	return WithRollouts(table, rollouts), nil
}

// rollouts reads the state of every rollout, by "namespace/name".
func (c *Cluster) rollouts(ctx context.Context, r Resource, namespace string) (map[string]Rollout, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	found := map[string]Rollout{}
	apps, opts := c.client.AppsV1(), metav1.ListOptions{Limit: pageSize}
	for {
		var next string
		var err error
		switch r.Name {
		case "deployments":
			var list *appsv1.DeploymentList
			if list, err = apps.Deployments(namespace).List(ctx, opts); err == nil {
				next = list.Continue
				for i := range list.Items {
					found[list.Items[i].Namespace+"/"+list.Items[i].Name] = deploymentRollout(&list.Items[i])
				}
			}
		case "statefulsets":
			var list *appsv1.StatefulSetList
			if list, err = apps.StatefulSets(namespace).List(ctx, opts); err == nil {
				next = list.Continue
				for i := range list.Items {
					found[list.Items[i].Namespace+"/"+list.Items[i].Name] = statefulRollout(&list.Items[i])
				}
			}
		default:
			var list *appsv1.DaemonSetList
			if list, err = apps.DaemonSets(namespace).List(ctx, opts); err == nil {
				next = list.Continue
				for i := range list.Items {
					found[list.Items[i].Namespace+"/"+list.Items[i].Name] = daemonRollout(&list.Items[i])
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", r.Name, err)
		}
		if opts.Continue = next; next == "" {
			return found, nil
		}
	}
}

// deploymentRollout trusts the cluster: it decides itself when a rollout takes too
// long, by default after 10 minutes without progress.
func deploymentRollout(d *appsv1.Deployment) Rollout {
	total := int32(1)
	if d.Spec.Replicas != nil {
		total = *d.Spec.Replicas
	}
	updated := min(d.Status.UpdatedReplicas, total)
	if total == 0 {
		return Rollout{State: "-"}
	}
	if d.Status.ObservedGeneration < d.Generation { // the status is still about the old version
		return Rollout{State: "updating"}
	}

	var progress *corev1.ConditionStatus
	reason, problem, refused := "", "", ""
	for i := range d.Status.Conditions {
		switch cond := &d.Status.Conditions[i]; cond.Type {
		case appsv1.DeploymentProgressing:
			status := cond.Status
			progress, reason, problem = &status, cond.Reason, cond.Message
		case appsv1.DeploymentReplicaFailure:
			if cond.Status == corev1.ConditionTrue {
				refused = cond.Message // such as a quota, which says more
			}
		}
	}
	if refused != "" {
		problem = refused
	}
	switch {
	case d.Spec.Paused && updated < total:
		return Rollout{State: counted("paused at", updated, total)}
	case progress != nil && *progress == corev1.ConditionFalse:
		return Rollout{State: counted(StuckRollout+" at", updated, total), Problem: clean(problem)}
	case reason == "NewReplicaSetAvailable", d.Spec.Paused:
		return Rollout{State: "done"}
	case progress != nil, updated < total, d.Status.AvailableReplicas < total:
		return Rollout{State: counted("updating", updated, total), Problem: clean(refused)}
	}
	return Rollout{State: "done"}
}

// statefulRollout can't say "stuck", because a StatefulSet has no deadline.
func statefulRollout(s *appsv1.StatefulSet) Rollout {
	total := int32(1)
	if s.Spec.Replicas != nil {
		total = *s.Spec.Replicas
	}
	updated := min(s.Status.UpdatedReplicas, total)
	switch update := s.Spec.UpdateStrategy; {
	case total == 0:
		return Rollout{State: "-"}
	case s.Status.ObservedGeneration < s.Generation:
		return Rollout{State: "updating"}
	case s.Status.CurrentRevision == s.Status.UpdateRevision:
		return Rollout{State: "done"}
	case update.Type == appsv1.OnDeleteStatefulSetStrategyType:
		return byHand(updated, total)
	case update.RollingUpdate != nil && update.RollingUpdate.Partition != nil && *update.RollingUpdate.Partition > 0 &&
		updated >= total-*update.RollingUpdate.Partition:
		return Rollout{State: counted("paused at", updated, total)} // the rest keeps the old version on purpose
	}
	return Rollout{State: counted("updating", updated, total)}
}

// daemonRollout can't say "stuck" either.
func daemonRollout(d *appsv1.DaemonSet) Rollout {
	total, updated := d.Status.DesiredNumberScheduled, d.Status.UpdatedNumberScheduled
	switch {
	case d.Status.ObservedGeneration < d.Generation:
		return Rollout{State: "updating"}
	case total == 0:
		return Rollout{State: "-"}
	case updated >= total:
		return Rollout{State: "done"}
	case d.Spec.UpdateStrategy.Type == appsv1.OnDeleteDaemonSetStrategyType:
		return byHand(updated, total)
	}
	return Rollout{State: counted("updating", updated, total)}
}

// byHand is for what gets the new version only when you delete the old pods.
func byHand(updated, total int32) Rollout {
	if updated >= total {
		return Rollout{State: "done"}
	}
	return Rollout{State: counted("by hand", updated, total)}
}

// counted says how many pods have the new version. They may not be ready yet.
func counted(words string, updated, total int32) string {
	return fmt.Sprintf("%s %d/%d", words, updated, total)
}

// WithRollouts adds the column, and puts stuck rollouts on top. Rollouts is nil if we
// could not read them.
func WithRollouts(t Table, rollouts map[string]Rollout) Table {
	at := min(len(t.Columns), 1+max(0, slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == "Ready" })))
	problems := false
	t = withColumn(t, at, RolloutColumn, func(row Row) string {
		r, known := rollouts[row.Namespace+"/"+row.Name]
		if !known {
			return "?" // also if it was made between our two questions
		}
		problems = problems || r.Problem != ""
		return r.State
	}, func(state string) int {
		switch {
		case strings.HasPrefix(state, StuckRollout):
			return 0
		case state == "done", state == "-", state == "?":
			return 2
		}
		return 1
	})
	if !problems {
		return t
	}
	// The whole message is too long for the list, so it is in the details.
	last := len(t.Columns)
	t.Columns = append(t.Columns, Column{Name: "Problem", Wide: true})
	for i, row := range t.Rows {
		if len(row.Cells) == last {
			t.Rows[i].Cells = append(slices.Clone(row.Cells), rollouts[row.Namespace+"/"+row.Name].Problem)
		}
	}
	return t
}
