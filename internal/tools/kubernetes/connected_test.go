package kubernetes

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPodsOf(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/shop/deployments/web":
			fmt.Fprint(w, `{"spec":{"selector":{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"tier","operator":"In","values":["a","b"]}]}}}`)
		case "/api/v1/namespaces/shop/services/web":
			fmt.Fprint(w, `{"spec":{"selector":{"app":"web"}}}`)
		case "/api/v1/namespaces/shop/services/outside":
			fmt.Fprint(w, `{"spec":{"type":"ExternalName"}}`)
		case "/api/v1/namespaces/shop/pods":
			if got := r.URL.Query().Get("labelSelector"); !strings.Contains(got, "app=web") {
				t.Errorf("asked for pods with %q", got)
			}
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"name":"web-1"},"spec":{"containers":[{"name":"app"}]}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	service := Resources[slices.IndexFunc(Resources, func(r Resource) bool { return r.Name == "services" })]
	for _, r := range []Resource{Deployments, service} {
		if pods, err := c.PodsOf(t.Context(), r, "shop", "web"); err != nil || len(pods) != 1 || pods[0].Containers != "app" {
			t.Errorf("%s: %+v, %v", r.Name, pods, err)
		}
	}
	// Without a selector it must not show every pod of the namespace.
	if pods, err := c.PodsOf(t.Context(), service, "shop", "outside"); err == nil {
		t.Errorf("got %+v", pods)
	}
}

func TestConnected(t *testing.T) {
	c := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		owner := func(kind, name string) string {
			return fmt.Sprintf(`"ownerReferences":[{"kind":%q,"name":%q,"controller":true,"apiVersion":"apps/v1","uid":"1"}]`, kind, name)
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/shop/pods/web-1-a":
			fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"web-1-a","labels":{"app":"web"},`+owner("ReplicaSet", "web-1")+`},"spec":{"nodeName":"n1",
				"volumes":[{"name":"v","configMap":{"name":"gone"}},{"name":"d","persistentVolumeClaim":{"claimName":"data"}}],
				"containers":[{"name":"app","envFrom":[{"configMapRef":{"name":"settings"}},{"secretRef":{"name":"maybe","optional":true}}],
				"env":[{"name":"P","valueFrom":{"secretKeyRef":{"name":"login","key":"p"}}}]}]}}`)
		case "/apis/apps/v1/namespaces/shop/replicasets/web-1":
			fmt.Fprint(w, `{"kind":"ReplicaSet","apiVersion":"apps/v1","metadata":{"name":"web-1",`+owner("Deployment", "web")+`}}`)
		case "/api/v1/namespaces/shop/services":
			fmt.Fprint(w, `{"kind":"ServiceList","apiVersion":"v1","items":[
				{"metadata":{"name":"web"},"spec":{"selector":{"app":"web"},"ports":[{"port":80,"targetPort":8080}]}},
				{"metadata":{"name":"other"},"spec":{"selector":{"app":"other"}}},{"metadata":{"name":"none"},"spec":{}}]}`)
		case "/apis/networking.k8s.io/v1/namespaces/shop/ingresses":
			fmt.Fprint(w, `{"kind":"IngressList","apiVersion":"networking.k8s.io/v1","items":[{"metadata":{"name":"front"},"spec":{"rules":[{"host":"shop.test","http":{"paths":[{"path":"/","backend":{"service":{"name":"web"}}}]}}]}}]}`)
		case "/api/v1/namespaces/shop/configmaps", "/api/v1/namespaces/shop/secrets", "/api/v1/namespaces/shop/persistentvolumeclaims":
			if !strings.Contains(r.Header.Get("Accept"), "as=Table") {
				t.Errorf("%s: must ask for names only", r.URL.Path)
			}
			name := map[string]string{"configmaps": "settings", "secrets": "login", "persistentvolumeclaims": "data"}[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]
			fmt.Fprintf(w, `{"kind":"Table","columnDefinitions":[{"name":"Name"}],"rows":[%s]}`, tableRow("shop", name, "", `"`+name+`"`))
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	links, err := c.Connected(t.Context(), "shop", "web-1-a")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range links {
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %s %s %v", l.Group, l.Name, l.Note, l.Missing)))
	}
	want := []string{
		"Managed by deployment/web through replicaset/web-1 false", "Runs on node/n1  false",
		"Reached by service/web 80 → 8080 false", "Reached by ingress/front shop.test/ false",
		"Needs configmap/gone does not exist true", "Needs configmap/settings  false",
		"Needs secret/maybe  false", "Needs secret/login  false", "Needs persistentvolumeclaim/data  false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
