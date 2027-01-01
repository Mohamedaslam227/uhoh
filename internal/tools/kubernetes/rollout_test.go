package kubernetes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDeploymentRollout(t *testing.T) {
	three, zero := int32(3), int32(0)
	progress := func(status corev1.ConditionStatus, reason string) appsv1.DeploymentCondition {
		return appsv1.DeploymentCondition{Type: appsv1.DeploymentProgressing, Status: status, Reason: reason, Message: "timed out"}
	}
	quota := appsv1.DeploymentCondition{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Message: "exceeded quota"}
	available := progress(corev1.ConditionTrue, "NewReplicaSetAvailable")
	late := progress(corev1.ConditionFalse, "ProgressDeadlineExceeded")

	for name, tt := range map[string]struct {
		replicas *int32
		paused   bool
		behind   bool // the status is older than the settings
		updated  int32
		ready    int32
		conds    []appsv1.DeploymentCondition
		want     Rollout
	}{
		"done":                 {replicas: &three, updated: 3, ready: 3, conds: []appsv1.DeploymentCondition{available}, want: Rollout{State: "done"}},
		"crashed later":        {replicas: &three, updated: 3, ready: 1, conds: []appsv1.DeploymentCondition{available}, want: Rollout{State: "done"}},
		"stuck":                {replicas: &three, updated: 1, ready: 3, conds: []appsv1.DeploymentCondition{late}, want: Rollout{"stuck at 1/3", "timed out"}},
		"stuck by a quota":     {replicas: &three, updated: 0, ready: 3, conds: []appsv1.DeploymentCondition{quota, late}, want: Rollout{"stuck at 0/3", "exceeded quota"}},
		"busy":                 {replicas: &three, updated: 2, ready: 3, conds: []appsv1.DeploymentCondition{progress(corev1.ConditionTrue, "ReplicaSetUpdated")}, want: Rollout{State: "updating 2/3"}},
		"paused":               {replicas: &three, paused: true, updated: 1, ready: 3, conds: []appsv1.DeploymentCondition{progress(corev1.ConditionUnknown, "DeploymentPaused")}, want: Rollout{State: "paused at 1/3"}},
		"just changed":         {replicas: &three, behind: true, updated: 3, ready: 3, conds: []appsv1.DeploymentCondition{late}, want: Rollout{State: "updating"}},
		"switched off":         {replicas: &zero, conds: []appsv1.DeploymentCondition{late}, want: Rollout{State: "-"}},
		"no deadline, done":    {replicas: &three, updated: 3, ready: 3, want: Rollout{State: "done"}},
		"no deadline, busy":    {replicas: &three, updated: 3, ready: 2, want: Rollout{State: "updating 3/3"}},
		"one copy by standard": {updated: 1, ready: 1, conds: []appsv1.DeploymentCondition{late}, want: Rollout{"stuck at 1/1", "timed out"}},
	} {
		d := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: tt.replicas, Paused: tt.paused},
			Status: appsv1.DeploymentStatus{UpdatedReplicas: tt.updated, AvailableReplicas: tt.ready, Conditions: tt.conds}}
		if tt.behind {
			d.Generation = 1
		}
		if got := deploymentRollout(d); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tt.want)
		}
	}
}

func TestOtherRollouts(t *testing.T) {
	three, two := int32(3), int32(2)
	set := func(current, update string, updated int32, strategy appsv1.StatefulSetUpdateStrategy) *appsv1.StatefulSet {
		return &appsv1.StatefulSet{Spec: appsv1.StatefulSetSpec{Replicas: &three, UpdateStrategy: strategy},
			Status: appsv1.StatefulSetStatus{CurrentRevision: current, UpdateRevision: update, UpdatedReplicas: updated}}
	}
	part := appsv1.StatefulSetUpdateStrategy{RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: &two}}
	onDelete := appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType}
	for want, s := range map[string]*appsv1.StatefulSet{
		"done":          set("a", "a", 3, appsv1.StatefulSetUpdateStrategy{}),
		"updating 1/3":  set("a", "b", 1, appsv1.StatefulSetUpdateStrategy{}),
		"updating 0/3":  set("a", "b", 0, part),
		"paused at 1/3": set("a", "b", 1, part),
		"by hand 1/3":   set("a", "b", 1, onDelete),
	} {
		if got := statefulRollout(s).State; got != want {
			t.Errorf("StatefulSet: got %q, want %q", got, want)
		}
	}

	daemon := func(updated int32, strategy appsv1.DaemonSetUpdateStrategyType) *appsv1.DaemonSet {
		return &appsv1.DaemonSet{Spec: appsv1.DaemonSetSpec{UpdateStrategy: appsv1.DaemonSetUpdateStrategy{Type: strategy}},
			Status: appsv1.DaemonSetStatus{DesiredNumberScheduled: 3, UpdatedNumberScheduled: updated}}
	}
	for want, d := range map[string]*appsv1.DaemonSet{
		"done": daemon(3, ""), "updating 1/3": daemon(1, ""), "by hand 1/3": daemon(1, appsv1.OnDeleteDaemonSetStrategyType),
		"-": {}, "updating": {ObjectMeta: metav1.ObjectMeta{Generation: 1}},
	} {
		if got := daemonRollout(d).State; got != want {
			t.Errorf("DaemonSet: got %q, want %q", got, want)
		}
	}
}

func TestStuckRolloutsComeFirst(t *testing.T) {
	allowed := true
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/apps/v1/namespaces/shop/deployments" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if strings.Contains(r.Header.Get("Accept"), "as=Table") {
			fmt.Fprintf(w, `{"columnDefinitions":[{"name":"Name"},{"name":"Ready"},{"name":"Age"},{"name":"Images","priority":1}],"rows":[%s,%s,%s]}`,
				tableRow("shop", "fine", "", `"fine","1/1","1d","img"`), tableRow("shop", "bad", "", `"bad","1/1","1d","img"`), tableRow("shop", "new", "", `"new","1/1","0s","img"`))
			return
		}
		if !allowed {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
			return
		}
		fmt.Fprint(w, `{"items":[
			{"metadata":{"namespace":"shop","name":"fine"},"spec":{"replicas":1},"status":{"updatedReplicas":1,"availableReplicas":1}},
			{"metadata":{"namespace":"shop","name":"bad"},"spec":{"replicas":1},"status":{"updatedReplicas":1,"conditions":[{"type":"Progressing","status":"False","message":"timed out"}]}}]}`)
	})
	read := func() string {
		t.Helper()
		table, err := c.List(t.Context(), Deployments, "shop")
		if err != nil {
			t.Fatal(err)
		}
		var rows []string
		for _, r := range table.Rows {
			if len(r.Cells) != len(table.Columns) {
				t.Errorf("%d cells for %d columns", len(r.Cells), len(table.Columns))
			}
			rows = append(rows, strings.Join(r.Cells, "|"))
		}
		return strings.Join(rows, "\n")
	}
	if got, want := read(), "bad|1/1|stuck at 1/1|1d|img|timed out\nfine|1/1|done|1d|img|\nnew|1/1|?|0s|img|"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	allowed = false
	if got, want := read(), "fine|1/1|?|1d|img\nbad|1/1|?|1d|img\nnew|1/1|?|0s|img"; got != want {
		t.Errorf("without permission, got:\n%s\nwant:\n%s", got, want)
	}
}
