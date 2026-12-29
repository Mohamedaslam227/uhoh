package kubernetes

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const webDeployment = `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"shop","uid":"u1","resourceVersion":"7",
	"annotations":{"deployment.kubernetes.io/revision":"3","kubectl.kubernetes.io/last-applied-configuration":"{}"},"labels":{"app.kubernetes.io/managed-by":"Helm"}},
	"spec":{"replicas":2,"selector":{"matchLabels":{"app":"web"}},"template":{"metadata":{"labels":{"app":"web"}},"spec":{"containers":[
	{"name":"app","image":"shop/web:3","env":[{"name":"NEW","value":"1"}]},{"name":"db","image":"postgres:16.2"}]}}},"status":{"replicas":2}}`

// fakeStore is a small Kubernetes that holds one Deployment and one pod, and
// applies patches with the same code as the real one.
type fakeStore struct {
	object  []byte
	version int
	writes  []string // everything that really changed something
}

func (f *fakeStore) start(t *testing.T) *Cluster {
	t.Helper()
	f.version = 7
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		refuse := func(code int, reason string) {
			w.WriteHeader(code)
			fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"message":%q,"code":%d}`, reason, reason, code)
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/horizontalpodautoscalers"):
			fmt.Fprint(w, `{"kind":"HorizontalPodAutoscalerList","apiVersion":"autoscaling/v2","items":[{"metadata":{"name":"web-hpa"},"spec":{"scaleTargetRef":{"kind":"Deployment","name":"web"},"maxReplicas":5}}]}`)
		case strings.HasSuffix(r.URL.Path, "/replicasets"):
			set := func(revision int, image string) string {
				return fmt.Sprintf(`{"metadata":{"name":"web-%d","annotations":{"deployment.kubernetes.io/revision":"%d"},"ownerReferences":[{"kind":"Deployment","name":"web","uid":"u1","controller":true}]},
					"spec":{"template":{"metadata":{"labels":{"app":"web","pod-template-hash":"x"}},"spec":{"containers":[{"name":"app","image":%q}]}}}}`, revision, revision, image)
			}
			fmt.Fprintf(w, `{"kind":"ReplicaSetList","apiVersion":"apps/v1","items":[%s,%s]}`, set(2, "shop/web:2"), set(3, "shop/web:3"))
		case strings.Contains(r.URL.Path, "/pods/"):
			if r.Method == http.MethodDelete {
				f.writes = append(f.writes, "delete "+string(body))
			}
			fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"web-1","uid":"p1","ownerReferences":[{"kind":"ReplicaSet","name":"web-3","controller":true}]}}`)
		case r.URL.Path != "/apis/apps/v1/namespaces/shop/deployments/web":
			refuse(http.StatusNotFound, "NotFound")
		case r.Method == http.MethodGet:
			w.Write(f.object)
		case r.Method == http.MethodPatch:
			var sent struct {
				Metadata struct{ ResourceVersion string }
			}
			json.Unmarshal(body, &sent)
			if v := sent.Metadata.ResourceVersion; v != "" && v != fmt.Sprint(f.version) {
				refuse(http.StatusConflict, "Conflict")
				return
			}
			var next []byte
			var err error
			if strings.Contains(r.Header.Get("Content-Type"), "strategic") {
				next, err = strategicpatch.StrategicMergePatch(f.object, body, appsv1.Deployment{})
			} else {
				next, err = jsonpatch.MergePatch(f.object, body)
			}
			if err != nil {
				refuse(http.StatusUnprocessableEntity, err.Error())
				return
			}
			if r.URL.Query().Get("dryRun") != "All" {
				f.version++
				f.object = []byte(strings.Replace(string(next), `"resourceVersion":"7"`, fmt.Sprintf(`"resourceVersion":"%d"`, f.version), 1))
				f.writes = append(f.writes, "patch "+string(body))
			}
			w.Write(next)
		}
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{client: client, rest: client.CoreV1().RESTClient()}
}

func TestChanges(t *testing.T) {
	tests := []struct {
		name     string
		change   func(*Cluster) (Change, error)
		diff     []string // lines that must be there
		not      string
		warnings []string
	}{
		{"restart", func(*Cluster) (Change, error) { return Restart(Deployments, "shop", "web", time.Unix(0, 0)), nil },
			[]string{"+        kubectl.kubernetes.io/restartedAt"}, "-", []string{"Helm manages"}},
		{"scale", func(*Cluster) (Change, error) { return Scale(Deployments, "shop", "web", 5), nil },
			[]string{"-  replicas: 2", "+  replicas: 5"}, "image", []string{"Helm manages", "web-hpa"}},
		{"image", func(*Cluster) (Change, error) {
			return SetImage(Deployments, "shop", "web", "db", "postgres:17.1"), nil
		},
			[]string{"-      - image: postgres:16.2", "+      - image: postgres:17.1"}, "shop/web:3", []string{"Helm manages", "16 to 17 will NOT start"}},
		// The old version must come back completely, without what was added later.
		{"roll back", func(c *Cluster) (Change, error) { return c.RollBack(t.Context(), "shop", "web", 2) },
			[]string{"-        image: shop/web:3", "+      - image: shop/web:2", "-        - name: NEW", "-      - image: postgres:16.2"}, "pod-template-hash", []string{"Helm manages"}},
		{"edit", func(c *Cluster) (Change, error) {
			text, err := c.Editable(t.Context(), Deployments, "shop", "web")
			if err != nil {
				return Change{}, err
			}
			if strings.Contains(text, "status") || strings.Contains(text, "last-applied") {
				t.Errorf("the text to edit has too much in it:\n%s", text)
			}
			return Edited(Deployments, "shop", "web", text, strings.Replace(text, "shop/web:3", "shop/web:4", 1))
		}, []string{"-        image: shop/web:3", "+        image: shop/web:4"}, "last-applied", []string{"Helm manages"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeStore{object: []byte(webDeployment)}
			c := f.start(t)
			change, err := tt.change(c)
			if err != nil {
				t.Fatal(err)
			}
			p, err := c.Preview(t.Context(), change)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.writes) != 0 {
				t.Fatalf("the preview changed something: %q", f.writes)
			}
			diff := strings.Join(p.Diff[min(2, len(p.Diff)):], "\n")
			for _, line := range tt.diff {
				if !strings.Contains(diff, line) {
					t.Errorf("the difference does not show %q:\n%s", line, diff)
				}
			}
			for _, line := range strings.Split(diff, "\n") {
				if (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")) && strings.Contains(line, tt.not) && tt.not != "-" {
					t.Errorf("the difference shows %q, which should not change:\n%s", tt.not, diff)
				}
			}
			if len(p.Warnings) != len(tt.warnings) {
				t.Errorf("warnings: %q", p.Warnings)
			}
			for _, w := range tt.warnings {
				if !strings.Contains(strings.Join(p.Warnings, "\n"), w) {
					t.Errorf("no warning %q in %q", w, p.Warnings)
				}
			}
			if err := c.Apply(t.Context(), change, p); err != nil {
				t.Fatal(err)
			}
			if len(f.writes) != 1 {
				t.Errorf("%d writes, want 1", len(f.writes))
			}
			if !strings.Contains(string(f.object), "last-applied") {
				t.Error("lost the note that kubectl apply needs")
			}
		})
	}
}

func TestApplyRefusesWhenSomebodyElseChangedIt(t *testing.T) {
	f := &fakeStore{object: []byte(webDeployment)}
	c := f.start(t)
	change := Scale(Deployments, "shop", "web", 5)
	p, err := c.Preview(t.Context(), change)
	if err != nil {
		t.Fatal(err)
	}
	// Only the status changed. That happens all the time and must not matter.
	f.object = []byte(strings.Replace(string(f.object), `"status":{"replicas":2}`, `"status":{"replicas":1}`, 1))
	saved := slices.Clone(f.object)
	if err := c.Apply(t.Context(), change, p); err != nil {
		t.Errorf("a new status is not a change: %v", err)
	}
	f.object, f.version, f.writes = []byte(strings.Replace(string(saved), "shop/web:3", "shop/web:9", 1)), 7, nil
	if err := c.Apply(t.Context(), change, p); err == nil || !strings.Contains(err.Error(), "somebody changed") || len(f.writes) != 0 {
		t.Errorf("got %v, writes %q", err, f.writes)
	}
	f.object, f.version = saved, 8 // it changed after our last look
	if err := c.Apply(t.Context(), change, p); err == nil || !strings.Contains(err.Error(), "same moment") || len(f.writes) != 0 {
		t.Errorf("got %v, writes %q", err, f.writes)
	}
}

func TestDeletePod(t *testing.T) {
	f := &fakeStore{object: []byte(webDeployment)}
	c := f.start(t)
	change := Delete(Pods, "shop", "web-1")
	p, err := c.Preview(t.Context(), change)
	if err != nil || len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "replicaset/web-3 will start a new one") || len(f.writes) != 0 {
		t.Fatalf("%+v, %v, writes %q", p, err, f.writes)
	}
	if err := c.Apply(t.Context(), change, p); err != nil || len(f.writes) != 1 || !strings.Contains(f.writes[0], `"uid":"p1"`) {
		t.Errorf("%v, writes %q", err, f.writes)
	}
}

func TestEditedRefuses(t *testing.T) {
	const text = "metadata:\n  name: web\nspec:\n  a: 1\n"
	for name, after := range map[string]string{
		"no change": text, "broken": "a: [", "other name": strings.Replace(text, "web", "x", 1), "written twice": text + "spec: {}\n",
	} {
		if c, err := Edited(Deployments, "shop", "web", text, after); err == nil {
			t.Errorf("%s: accepted as %v", name, c.patch)
		}
	}
	if Secrets.CanEdit() {
		t.Error("Secrets must not be editable, because that downloads their values")
	}
}

func TestTimeline(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		row := func(name, image, created string) string {
			return fmt.Sprintf(`{"cells":[%q,%q],"object":{"metadata":{"namespace":"shop","name":%q,"creationTimestamp":%q,"ownerReferences":[{"name":"web","controller":true}]}}}`, name, image, name, created)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/replicasets"):
			fmt.Fprintf(w, `{"kind":"Table","columnDefinitions":[{"name":"Name"},{"name":"Images","priority":1}],"rows":[%s,%s,%s]}`,
				row("web-c", "web:2", "2026-01-03T00:00:00Z"), row("web-a", "web:1", "2026-01-01T00:00:00Z"), row("web-b", "web:2", "2026-01-02T00:00:00Z"))
		default: // no permission for Helm and events
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","status":"Failure","reason":"Forbidden","code":403}`)
		}
	})
	table, err := c.List(t.Context(), Changes, "shop")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range table.Rows {
		got = append(got, strings.Join(r.Cells[1:], "|"))
	}
	want := []string{"new version|web|settings changed, same image", "new version|web|web:1 → web:2", "first kept version|web|web:1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
