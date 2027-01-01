package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// Resource is a kind of thing in a cluster that we can list.
type Resource struct {
	Title      string // shown in the sidebar
	Group      string // the sidebar heading
	Name       string // the name in the API and in kubectl
	Singular   string
	Path       string // where the API serves it
	Namespaced bool
}

var (
	Pods        = Resource{"Pods", "Workloads", "pods", "pod", "/api/v1", true}
	Deployments = Resource{"Deployments", "Workloads", "deployments", "deployment", "/apis/apps/v1", true}
	Secrets     = Resource{"Secrets", "Config", "secrets", "secret", "/api/v1", true}
	CronJobs    = Resource{"CronJobs", "Workloads", "cronjobs", "cronjob", "/apis/batch/v1", true}
	Services    = Resource{"Services", "Network", "services", "service", "/api/v1", true}
	Nodes       = Resource{"Nodes", "Cluster", "nodes", "node", "/api/v1", false}
	Events      = Resource{"Events", "Cluster", "events", "event", "/api/v1", true}
	// Helm releases are not a Kubernetes resource. Helm keeps them in Secrets.
	Helm = Resource{"Helm releases", "Workloads", "helm", "release", "", true}
)

// Resources is the sidebar, in order.
var Resources = []Resource{
	Pods,
	Deployments,
	{"StatefulSets", "Workloads", "statefulsets", "statefulset", "/apis/apps/v1", true},
	{"DaemonSets", "Workloads", "daemonsets", "daemonset", "/apis/apps/v1", true},
	{"Jobs", "Workloads", "jobs", "job", "/apis/batch/v1", true},
	CronJobs,
	Helm,
	Changes,
	Services,
	{"Ingresses", "Network", "ingresses", "ingress", "/apis/networking.k8s.io/v1", true},
	{"ConfigMaps", "Config", "configmaps", "configmap", "/api/v1", true},
	Secrets,
	{"Volume claims", "Storage", "persistentvolumeclaims", "persistentvolumeclaim", "/api/v1", true},
	Nodes,
	{"Namespaces", "Cluster", "namespaces", "namespace", "/api/v1", false},
	Events,
}

// Table is a list of things with ready-made columns.
type Table struct {
	Columns []Column
	Rows    []Row
}

type Column struct {
	Name string
	Wide bool // extra detail, not shown in the list
}

type Row struct {
	Namespace, Name string
	UID             string
	Owner           string // the name of what manages it
	Created         time.Time
	Labels          map[string]string
	Cells           []string
}

// tableFormat asks the cluster for the same columns kubectl prints. That works
// for every resource, and the rows carry only names and labels, never contents.
// So listing Secrets does not download their values.
const tableFormat = "application/json;as=Table;v=v1;g=meta.k8s.io"

// List returns any resource as a table. An empty namespace means all.
func (c *Cluster) List(ctx context.Context, r Resource, namespace string) (Table, error) {
	switch r.Name {
	case Helm.Name:
		return c.helmReleases(ctx, namespace)
	case Changes.Name:
		return c.changes(ctx, namespace)
	case Events.Name:
		events, err := c.Events(ctx, namespace, "")
		return eventTable(events), err
	case Services.Name:
		if r.Path == Services.Path { // Knative has "services" too
			return c.services(ctx, namespace)
		}
	case Nodes.Name:
		if r.Path == Nodes.Path {
			return c.nodes(ctx)
		}
	case CronJobs.Name:
		if r.Path == CronJobs.Path {
			return c.cronJobs(ctx, namespace)
		}
	case "deployments", "statefulsets", "daemonsets":
		if r.Path == Deployments.Path {
			return c.withRollouts(ctx, r, namespace)
		}
	}
	return c.list(ctx, r, namespace, "")
}

func (c *Cluster) list(ctx context.Context, r Resource, namespace, labels string) (Table, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()

	var table Table
	next := ""
	for {
		request := c.rest.Get().AbsPath(path(r, namespace, "")).
			SetHeader("Accept", tableFormat).
			Param("limit", fmt.Sprint(pageSize))
		if labels != "" {
			request.Param("labelSelector", labels)
		}
		if next != "" {
			request.Param("continue", next)
		}
		data, err := request.DoRaw(ctx)
		if err != nil {
			return Table{}, fmt.Errorf("list %s: %w", r.Name, err)
		}
		var page metav1.Table
		if err := json.Unmarshal(data, &page); err != nil {
			return Table{}, fmt.Errorf("read %s: %w", r.Name, err)
		}

		if table.Columns == nil {
			for _, col := range page.ColumnDefinitions {
				table.Columns = append(table.Columns, Column{Name: col.Name, Wide: col.Priority > 0})
			}
		}
		for _, row := range page.Rows {
			var object metav1.PartialObjectMetadata
			if err := json.Unmarshal(row.Object.Raw, &object); err != nil {
				return Table{}, fmt.Errorf("read %s: %w", r.Name, err)
			}
			cells := make([]string, len(row.Cells))
			for i, cell := range row.Cells {
				cells[i] = cellText(cell)
			}
			table.Rows = append(table.Rows, Row{
				Namespace: object.Namespace,
				Name:      object.Name,
				UID:       string(object.UID),
				Created:   object.CreationTimestamp.Time,
				Labels:    object.Labels,
				Owner:     ownerOf(&object),
				Cells:     cells,
			})
		}
		if next = page.Continue; next == "" {
			return table, nil
		}
	}
}

func ownerOf(o *metav1.PartialObjectMetadata) string {
	if owner := metav1.GetControllerOf(o); owner != nil {
		return owner.Name
	}
	return ""
}

func cellText(cell any) string {
	switch v := cell.(type) {
	case nil:
		return ""
	case float64: // JSON has only one kind of number
		return fmt.Sprintf("%g", v)
	default:
		return clean(fmt.Sprint(v))
	}
}

func path(r Resource, namespace, name string) string {
	p := r.Path
	if r.Namespaced && namespace != "" {
		p += "/namespaces/" + namespace
	}
	p += "/" + r.Name
	if name != "" {
		p += "/" + name
	}
	return p
}

// YAML returns one object as text. Secrets are refused, so their values never
// reach this computer.
func (c *Cluster) YAML(ctx context.Context, r Resource, namespace, name string) (string, error) {
	if r.Name == Secrets.Name || r.Path == "" {
		return "", fmt.Errorf("%s are not shown, to protect what is inside", r.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	data, err := c.rest.Get().AbsPath(path(r, namespace, name)).SetHeader("Accept", "application/json").DoRaw(ctx)
	if err != nil {
		return "", fmt.Errorf("get %s %s: %w", r.Singular, name, err)
	}

	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return "", fmt.Errorf("read %s %s: %w", r.Singular, name, err)
	}
	if meta, ok := object["metadata"].(map[string]any); ok {
		// Bookkeeping that is longer than the object itself.
		delete(meta, "managedFields")
		if notes, ok := meta["annotations"].(map[string]any); ok {
			delete(notes, "kubectl.kubernetes.io/last-applied-configuration")
		}
	}
	text, err := yaml.Marshal(object)
	return string(text), err
}
