package kubernetes

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LastRunColumn says how a CronJob is doing, such as "failed".
const LastRunColumn = "Last run"

// These start the words in that column if something is wrong.
const (
	FailedRun = "failed"
	LateRun   = "late"
	NoSuccess = "no success"
)

// lateAfter allows for a busy cluster, and for clocks that differ a little.
const lateAfter = 5 * time.Minute

// Runs is how a CronJob is doing.
type Runs struct {
	State   string // such as "fine", "failed" or "late 3h"
	Problem string
}

func (c *Cluster) cronJobs(ctx context.Context, namespace string) (Table, error) {
	var (
		wait  sync.WaitGroup
		table Table
		runs  map[string]Runs
		err   error
	)
	wait.Go(func() { table, err = c.list(ctx, CronJobs, namespace, "") })
	wait.Go(func() { runs, _ = c.runs(ctx, namespace, time.Now()) }) // without them, the table says "?"
	wait.Wait()
	if err != nil {
		return Table{}, err
	}
	return WithRuns(table, runs), nil
}

// runs reads how every CronJob is doing, by "namespace/name".
func (c *Cluster) runs(ctx context.Context, namespace string, now time.Time) (map[string]Runs, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	// The CronJobs go first. A Job that starts in between then only adds news.
	var crons []batchv1.CronJob
	opts := metav1.ListOptions{Limit: pageSize}
	for {
		list, err := c.client.BatchV1().CronJobs(namespace).List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("list cronjobs: %w", err)
		}
		crons = append(crons, list.Items...)
		if opts.Continue = list.Continue; opts.Continue == "" {
			break
		}
	}

	ended := map[string]*batchv1.Job{} // the newest Job of each CronJob that is done
	for {
		list, err := c.client.BatchV1().Jobs(namespace).List(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("list jobs: %w", err)
		}
		for i := range list.Items {
			job := &list.Items[i]
			owner := metav1.GetControllerOf(job)
			if owner == nil || owner.Kind != "CronJob" || ending(job) == nil {
				continue
			}
			key := job.Namespace + "/" + owner.Name
			if known := ended[key]; known == nil || job.CreationTimestamp.After(known.CreationTimestamp.Time) {
				ended[key] = job
			}
		}
		if opts.Continue = list.Continue; opts.Continue == "" {
			break
		}
	}

	found := make(map[string]Runs, len(crons))
	for i := range crons {
		key := crons[i].Namespace + "/" + crons[i].Name
		found[key] = runsOf(&crons[i], ended[key], now)
	}
	return found, nil
}

// ending is how a Job ended, or nil if it is not done.
func ending(job *batchv1.Job) *batchv1.JobCondition {
	for i := range job.Status.Conditions {
		c := &job.Status.Conditions[i]
		if c.Status == corev1.ConditionTrue && (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) {
			return c
		}
	}
	return nil
}

// runsOf judges one CronJob. Last is its newest Job that is done, or nil if the cluster
// doesn't have one any more.
func runsOf(c *batchv1.CronJob, last *batchv1.Job, now time.Time) Runs {
	success := "no success yet"
	if c.Status.LastSuccessfulTime != nil {
		success = "last success " + Age(c.Status.LastSuccessfulTime.Time, now) + " ago"
	}
	running := len(c.Status.Active) > 0
	if c.Spec.Suspend != nil && *c.Spec.Suspend {
		return Runs{State: "paused"}
	}

	// A run that waits for the one before it is not late.
	waits := running && c.Spec.ConcurrencyPolicy == batchv1.ForbidConcurrent
	if due, certain := nextRun(c); !waits && !due.IsZero() && now.Sub(due) > lateAfter {
		if !certain {
			return Runs{LateRun, "It missed at least one run, " + success}
		}
		return Runs{LateRun + " " + Age(due, now), "It had to start " + due.Local().Format("2 Jan 15:04") + ", " + success}
	}

	if last != nil {
		end := ending(last)
		// Jobs that worked can be deleted sooner than failed ones, so the newest Job we
		// see may have failed before the last success.
		ended := last.CreationTimestamp.Time
		if end != nil && end.LastTransitionTime.After(ended) {
			ended = end.LastTransitionTime.Time
		}
		worked := c.Status.LastSuccessfulTime != nil && c.Status.LastSuccessfulTime.After(ended)
		if end != nil && end.Type == batchv1.JobFailed && !worked {
			state := FailedRun
			if running {
				state += ", runs again"
			}
			return Runs{state, clean(strings.TrimSuffix(end.Message, ".")) + ", " + success}
		}
	}
	started := c.Status.LastScheduleTime
	switch {
	case running:
		return Runs{State: "running"}
	case started == nil:
		return Runs{State: "not yet"}
	case (last == nil || last.CreationTimestamp.Before(started)) && now.Sub(started.Time) > lateAfter &&
		(c.Status.LastSuccessfulTime == nil || c.Status.LastSuccessfulTime.Before(started)):
		// The Job is gone, so we can't say that it failed.
		return Runs{NoSuccess, "The last run is gone, and did not report success, " + success}
	}
	return Runs{State: "fine"}
}

// nextRun is when the run after the last one had to start, or zero if we can't tell.
// Without a time zone in the CronJob, the cluster uses its own, which we don't know.
// If UTC doesn't explain the last run, we are not certain, and wait one run longer.
func nextRun(c *batchv1.CronJob) (due time.Time, certain bool) {
	if strings.Contains(c.Spec.Schedule, "TZ") {
		return time.Time{}, false // an old way to set the zone, that Kubernetes refuses now
	}
	schedule, err := cron.ParseStandard(c.Spec.Schedule)
	if err != nil {
		return time.Time{}, false
	}
	zone, known := time.UTC, false
	if c.Spec.TimeZone != nil {
		if zone, err = time.LoadLocation(*c.Spec.TimeZone); err != nil {
			return time.Time{}, false
		}
		known = true
	}

	from := c.CreationTimestamp.Time
	if last := c.Status.LastScheduleTime; last != nil {
		from = last.Time
		known = known || schedule.Next(from.In(zone).Add(-time.Second)).Equal(from)
	}
	if from.IsZero() {
		return time.Time{}, false
	}
	due = schedule.Next(from.In(zone))
	if !known && !due.IsZero() {
		due = schedule.Next(due)
	}
	return due, known
}

// WithRuns adds the column, and puts CronJobs with a problem on top. Runs is nil if we
// could not read them.
func WithRuns(t Table, runs map[string]Runs) Table {
	problems := false
	t = withColumn(t, 1, LastRunColumn, func(row Row) string {
		r, known := runs[row.Namespace+"/"+row.Name]
		if !known {
			return "?"
		}
		problems = problems || r.Problem != ""
		return r.State
	}, func(state string) int {
		if i := slices.IndexFunc([]string{FailedRun, LateRun, NoSuccess}, func(s string) bool { return strings.HasPrefix(state, s) }); i >= 0 {
			return i
		}
		return 3
	})
	if !problems {
		return t
	}
	return withProblem(t, func(row Row) string { return runs[row.Namespace+"/"+row.Name].Problem })
}
