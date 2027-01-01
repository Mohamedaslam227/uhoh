package kubernetes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// fakeAPI answers like a cluster. Any request that is not a GET fails the test,
// because this tool must only read.
func fakeAPI(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *Cluster {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s: only reading is allowed", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		answer(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return &Cluster{Name: "test", client: client, rest: client.CoreV1().RESTClient()}
}

func tableRow(namespace, name, labels, cells string) string {
	return fmt.Sprintf(`{"cells":[%s],"object":{"metadata":{"namespace":%q,"name":%q,"labels":{%s},"creationTimestamp":"2026-01-01T00:00:00Z"}}}`,
		cells, namespace, name, labels)
}

func TestListReadsAllPages(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/batch/v1/namespaces/shop/jobs" || !strings.Contains(r.Header.Get("Accept"), "as=Table") {
			t.Errorf("unexpected request %s, Accept %q", r.URL, r.Header.Get("Accept"))
		}
		if r.URL.Query().Get("continue") == "" {
			fmt.Fprintf(w, `{"metadata":{"continue":"more"},"columnDefinitions":[{"name":"Name"},{"name":"Up-to-date"},{"name":"Images","priority":1}],"rows":[%s]}`,
				tableRow("shop", "a", "", `"a",3,"img"`))
			return
		}
		fmt.Fprintf(w, `{"metadata":{},"rows":[%s]}`, tableRow("shop", "b", "", `"b",null,"img"`))
	})
	table, err := c.List(t.Context(), Resource{Name: "jobs", Path: "/apis/batch/v1", Namespaced: true}, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Rows) != 2 || table.Rows[0].Cells[1] != "3" || table.Rows[1].Cells[1] != "" {
		t.Errorf("rows: %+v", table.Rows)
	}
	if len(table.Columns) != 3 || !table.Columns[2].Wide {
		t.Errorf("columns: %+v", table.Columns)
	}
}

func TestHelmReadsOnlyLabels(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept"), "as=Table") {
			t.Error("asked for full Secrets, which would download their values")
		}
		label := func(name, version, status string) string {
			return fmt.Sprintf(`"name":%q,"version":%q,"status":%q`, name, version, status)
		}
		fmt.Fprintf(w, `{"rows":[%s,%s,%s]}`,
			tableRow("shop", "s1", label("web", "9", "superseded"), ""),
			tableRow("shop", "s2", label("web", "10", "deployed"), ""),
			tableRow("shop", "s3", label("db", "1", "failed"), ""))
	})
	table, err := c.List(t.Context(), Helm, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Rows) != 2 || table.Rows[1].Name != "web" || table.Rows[1].Cells[1] != "10" {
		t.Errorf("want db and web at revision 10: %+v", table.Rows)
	}
	history, err := c.HelmHistory(t.Context(), "shop", "web")
	if err != nil || len(history) != 2 || history[0].Number != 10 || !history[0].Current {
		t.Errorf("history %+v, %v", history, err)
	}
}

func TestSecretContentsAreNeverRequested(t *testing.T) {
	c := fakeAPI(t, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("requested %s", r.URL) })
	if _, err := c.YAML(t.Context(), Secrets, "shop", "password"); err == nil {
		t.Error("want a refusal")
	}
}

func TestYAMLDropsBookkeeping(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"kind":"Pod","metadata":{"name":"a","managedFields":[{"x":1}],"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{}","keep":"me"}}}`)
	})
	text, err := c.YAML(t.Context(), Pods, "shop", "a")
	if err != nil || strings.Contains(text, "managedFields") || strings.Contains(text, "last-applied") || !strings.Contains(text, "keep: me") {
		t.Errorf("%v\n%s", err, text)
	}
}

func TestUsage(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"n1"},"usage":{"cpu":"500m","memory":"1Gi"}}]}`)
		case "/apis/metrics.k8s.io/v1beta1/pods":
			fmt.Fprint(w, `{"items":[{"metadata":{"namespace":"shop","name":"a"},"containers":[{"usage":{"cpu":"1500000n","memory":"1Mi"}},{"usage":{"cpu":"10m","memory":"1Mi"}}]}]}`)
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"name":"n1"},"status":{"allocatable":{"cpu":"2","memory":"4Gi"},"conditions":[{"type":"Ready","status":"True"}]}}]}`)
		}
	})
	u, err := c.Usage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := u.Nodes[0]; !n.Ready || n.Used.CPU != 500 || n.Capacity.CPU != 2000 || n.Capacity.Memory != 4<<30 {
		t.Errorf("node %+v", n)
	}
	if p := u.Pods["shop/a"]; p.CPU != 12 || p.Memory != 2<<20 {
		t.Errorf("pod %+v, want 12 thousandths of a core and 2 MiB", p)
	}
}
