package kubernetes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const serviceColumns = `"columnDefinitions":[{"name":"Name"},{"name":"Type"},{"name":"Selector","priority":1}]`

func serviceRows() string {
	var rows []string
	for _, s := range [][3]string{
		{"fine", "ClusterIP", "app=fine"}, {"half", "ClusterIP", "app=half"}, {"empty", "ClusterIP", "app=gone"},
		{"down", "ClusterIP", "app=down"}, {"headless", "ClusterIP", "app=db"}, {"outside", "ExternalName", "<none>"}, {"by-hand", "ClusterIP", "<none>"},
	} {
		rows = append(rows, tableRow("shop", s[0], "", fmt.Sprintf("%q,%q,%q", s[0], s[1], s[2])))
	}
	return strings.Join(rows, ",")
}

func TestServicesSayWhoAnswers(t *testing.T) {
	slice := func(service, endpoints string) string {
		return fmt.Sprintf(`{"metadata":{"namespace":"shop","name":"x","labels":{"kubernetes.io/service-name":%q}},"endpoints":[%s]}`, service, endpoints)
	}
	pod := func(name, address, conditions string) string {
		return fmt.Sprintf(`{"addresses":[%q],"targetRef":{"kind":"Pod","name":%q},"conditions":{%s}}`, address, name, conditions)
	}
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/shop/services":
			fmt.Fprintf(w, `{%s,"rows":[%s]}`, serviceColumns, serviceRows())
		case "/apis/discovery.k8s.io/v1/namespaces/shop/endpointslices":
			if r.URL.Query().Get("continue") == "" {
				fmt.Fprintf(w, `{"metadata":{"continue":"more"},"items":[%s]}`, strings.Join([]string{
					slice("fine", pod("a", "10.0.0.1", `"ready":true`)),
					slice("fine", pod("a", "fd00::1", `"ready":true`)), // the same pod, with IPv6
					slice("half", pod("a", "10.0.0.1", `"ready":true`)),
				}, ","))
				return
			}
			fmt.Fprintf(w, `{"metadata":{},"items":[%s]}`, strings.Join([]string{
				slice("half", pod("b", "10.0.0.2", `"ready":false`)+","+pod("old", "10.0.0.3", `"ready":false,"serving":true,"terminating":true`)),
				slice("down", pod("a", "10.0.0.4", `"ready":false`)),
				slice("empty", ""),
				slice("headless", pod("db-0", "10.0.0.5", `"ready":true,"serving":false`)),
			}, ","))
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	table, err := c.List(t.Context(), Services, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if table.Columns[1].Name != PodsReadyColumn || !table.Columns[3].Wide {
		t.Errorf("columns: %+v", table.Columns)
	}
	var got []string
	for _, r := range table.Rows {
		got = append(got, r.Cells[0]+" "+r.Cells[1])
	}
	want := "down 0/1, headless 0/1, empty no pods, half 1/2, fine 1/1, outside -, by-hand -"
	if strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
}

// Not knowing is different from having no pods.
func TestServicesWithoutPermission(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "endpointslices") {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
			return
		}
		fmt.Fprintf(w, `{%s,"rows":[%s]}`, serviceColumns, serviceRows())
	})
	table, err := c.List(t.Context(), Services, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got := table.Rows[0].Cells[1]; len(table.Rows) != 7 || got != "?" {
		t.Errorf("got %q in %d rows, want ? in 7", got, len(table.Rows))
	}
}

func TestOtherServicesStayAsTheyAre(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/serving.knative.dev/v1/services" {
			t.Errorf("unexpected request %s", r.URL)
		}
		fmt.Fprintf(w, `{%s,"rows":[%s]}`, serviceColumns, serviceRows())
	})
	table, err := c.List(t.Context(), Resource{Name: "services", Path: "/apis/serving.knative.dev/v1", Namespaced: true}, "")
	if err != nil || len(table.Columns) != 3 {
		t.Errorf("columns %+v, error %v", table.Columns, err)
	}
}
