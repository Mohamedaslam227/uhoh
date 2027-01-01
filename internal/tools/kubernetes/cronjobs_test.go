package kubernetes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunsOf(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	at := func(day, hour, minute int) *metav1.Time {
		v := metav1.NewTime(time.Date(2026, 6, day, hour, minute, 0, 0, time.UTC))
		return &v
	}
	yes, berlin := true, "Europe/Berlin" // 2 hours before UTC in June
	job := func(kind batchv1.JobConditionType) *batchv1.Job {
		return &batchv1.Job{Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: kind, Status: corev1.ConditionTrue, Message: "too many tries."}}}}
	}
	old := func(j *batchv1.Job, when *metav1.Time) *batchv1.Job {
		j.CreationTimestamp, j.Status.Conditions[0].LastTransitionTime = *when, *when
		return j
	}
	active := []corev1.ObjectReference{{Name: "x"}}

	for name, tt := range map[string]struct {
		schedule       string
		zone           *string
		last, success  *metav1.Time
		active         []corev1.ObjectReference
		suspend        *bool
		policy         batchv1.ConcurrencyPolicy
		job            *batchv1.Job
		state, problem string
	}{
		"fine":             {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(10, 3, 1), job: job(batchv1.JobComplete), state: "fine"},
		"failed":           {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(8, 3, 1), job: old(job(batchv1.JobFailed), at(10, 3, 5)), state: "failed", problem: "too many tries, last success 2d ago"},
		"failed and busy":  {schedule: "0 3 * * *", last: at(10, 3, 0), active: active, job: job(batchv1.JobFailed), state: "failed, runs again", problem: "no success yet"},
		"late":             {schedule: "0 * * * *", last: at(10, 8, 0), success: at(10, 8, 1), job: job(batchv1.JobComplete), state: "late 3h", problem: "last success 3h ago"},
		"a little late":    {schedule: "58 * * * *", last: at(10, 10, 58), success: at(10, 10, 59), job: job(batchv1.JobComplete), state: "fine"},
		"waits for itself": {schedule: "0 * * * *", last: at(10, 8, 0), active: active, policy: batchv1.ForbidConcurrent, state: "running"},
		"paused":           {schedule: "0 * * * *", last: at(1, 8, 0), suspend: &yes, state: "paused"},
		"the job is gone":  {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(9, 3, 1), state: "no success", problem: "did not report success"},
		"worked since":     {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(10, 3, 1), job: old(job(batchv1.JobFailed), at(9, 3, 0)), state: "fine"},
		"only an old job":  {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(9, 3, 1), job: old(job(batchv1.JobComplete), at(9, 3, 0)), state: "no success", problem: "did not report success"},
		"cleaned up":       {schedule: "0 3 * * *", last: at(10, 3, 0), success: at(10, 3, 1), state: "fine"},
		"just made":        {schedule: "0 3 * * *", state: "not yet"},
		"with a zone":      {schedule: "0 13 * * *", zone: &berlin, last: at(9, 11, 0), success: at(9, 11, 1), state: "late 1h", problem: "last success"},
		"odd schedule":     {schedule: "TZ=0", last: at(1, 1, 0), success: at(1, 1, 1), state: "fine"},
		// This cluster is not in UTC: 03:00 there is 01:00 here. The next run is tomorrow at 01:00.
		"another zone, on time": {schedule: "0 3 * * *", last: at(10, 1, 0), success: at(10, 1, 1), state: "fine"},
		"another zone, late":    {schedule: "0 3 * * *", last: at(8, 1, 0), success: at(8, 1, 1), state: "late", problem: "missed at least one run"},
	} {
		c := &batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{CreationTimestamp: *at(10, 11, 0)},
			Spec:       batchv1.CronJobSpec{Schedule: tt.schedule, TimeZone: tt.zone, Suspend: tt.suspend, ConcurrencyPolicy: tt.policy},
			Status:     batchv1.CronJobStatus{LastScheduleTime: tt.last, LastSuccessfulTime: tt.success, Active: tt.active},
		}
		got := runsOf(c, tt.job, now)
		if got.State != tt.state || !strings.Contains(got.Problem, tt.problem) || tt.problem == "" && got.Problem != "" {
			t.Errorf("%s: got %+v, want %q with %q", name, got, tt.state, tt.problem)
		}
	}
}

func TestCronJobsWithAProblemComeFirst(t *testing.T) {
	recent := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		job := func(name, owner, kind, created string) string {
			return fmt.Sprintf(`{"metadata":{"namespace":"shop","name":%q,"creationTimestamp":%q,"ownerReferences":[{"kind":"CronJob","name":%q,"controller":true,"apiVersion":"batch/v1","uid":"1"}]},
				"status":{"conditions":[{"type":%q,"status":"True","message":"too many tries"}]}}`, name, created, owner, kind)
		}
		cron := func(name, success string) string {
			return fmt.Sprintf(`{"metadata":{"namespace":"shop","name":%q,"creationTimestamp":%q},"spec":{"schedule":"0 0 1 1 *"},"status":{"lastScheduleTime":%q,"lastSuccessfulTime":%q}}`, name, recent, recent, success)
		}
		switch {
		case r.URL.Path == "/apis/batch/v1/namespaces/shop/jobs":
			fmt.Fprintf(w, `{"items":[%s,%s,%s]}`, job("a-2", "repaired", "Complete", "2026-01-02T00:00:00Z"), job("a-1", "repaired", "Failed", "2026-01-01T00:00:00Z"),
				job("b-1", "bad", "Failed", "2026-01-01T00:00:00Z"))
		case r.URL.Path != "/apis/batch/v1/namespaces/shop/cronjobs":
			t.Errorf("unexpected request %s", r.URL)
		case strings.Contains(r.Header.Get("Accept"), "as=Table"):
			fmt.Fprintf(w, `{"columnDefinitions":[{"name":"Name"},{"name":"Schedule"}],"rows":[%s,%s]}`,
				tableRow("shop", "repaired", "", `"repaired","0 0 1 1 *"`), tableRow("shop", "bad", "", `"bad","0 0 1 1 *"`))
		default:
			fmt.Fprintf(w, `{"items":[%s,%s]}`, cron("repaired", recent), cron("bad", "2025-12-31T00:00:00Z"))
		}
	})
	table, err := c.List(t.Context(), CronJobs, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Rows) != 2 || table.Rows[0].Cells[0] != "bad" || table.Rows[0].Cells[1] != "failed" || !strings.HasPrefix(table.Rows[0].Cells[3], "too many tries") ||
		table.Rows[1].Cells[1] != "fine" {
		t.Errorf("rows: %+v", table.Rows)
	}
}
