package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// HasPods says if a resource chooses pods, so it can show their logs together.
func (r Resource) HasPods() bool {
	return slices.Contains([]string{"deployments", "statefulsets", "daemonsets", "replicasets", "jobs", "services"}, r.Name)
}

// PodsOf lists the pods that belong to a Deployment, a Service and so on.
func (c *Cluster) PodsOf(ctx context.Context, r Resource, namespace, name string) ([]Pod, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	raw, err := c.rest.Get().AbsPath(r.Path, "namespaces", namespace, r.Name, name).DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("get %s %s: %w", r.Singular, name, err)
	}
	var object struct {
		Spec struct {
			Selector json.RawMessage `json:"selector"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("read %s %s: %w", r.Singular, name, err)
	}
	chosen := labels.Nothing()
	if r.Name == "services" { // only a list of labels
		var set map[string]string
		err = json.Unmarshal(object.Spec.Selector, &set)
		if len(set) > 0 {
			chosen = labels.SelectorFromSet(set)
		}
	} else {
		var selector metav1.LabelSelector
		if err = json.Unmarshal(object.Spec.Selector, &selector); err == nil {
			chosen, err = metav1.LabelSelectorAsSelector(&selector)
		}
	}
	if err != nil || chosen.Empty() || chosen.String() == labels.Nothing().String() {
		return nil, fmt.Errorf("%s %s does not choose any pods", r.Singular, name)
	}
	list, err := c.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: chosen.String()})
	if err != nil {
		return nil, fmt.Errorf("list the pods of %s: %w", name, err)
	}
	pods := make([]Pod, 0, len(list.Items))
	for i := range list.Items {
		pods = append(pods, podFrom(&list.Items[i]))
	}
	return pods, nil
}

// Link is something that a pod needs, or that needs the pod.
type Link struct {
	Group, Name, Note string
	Missing           bool // the pod asks for it, but it doesn't exist
}

// Connected finds what a pod works with. Of ConfigMaps and Secrets it reads only
// the names. What we may not read is left out.
func (c *Cluster) Connected(ctx context.Context, namespace, pod string) ([]Link, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	p, err := c.client.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get pod %s: %w", pod, err)
	}
	var links []Link
	add := func(group, name, note string) {
		links = append(links, Link{Group: group, Name: clean(name), Note: clean(note)})
	}

	if owner := metav1.GetControllerOf(p); owner != nil {
		add("Managed by", strings.ToLower(owner.Kind)+"/"+owner.Name, "")
		if owner.Kind == "ReplicaSet" {
			if set, err := c.client.AppsV1().ReplicaSets(namespace).Get(ctx, owner.Name, metav1.GetOptions{}); err == nil {
				if above := metav1.GetControllerOf(set); above != nil {
					links[0] = Link{Group: "Managed by", Name: clean(strings.ToLower(above.Kind) + "/" + above.Name), Note: "through replicaset/" + clean(owner.Name)}
				}
			}
		}
	}
	if p.Spec.NodeName != "" {
		add("Runs on", "node/"+p.Spec.NodeName, "")
	}

	reached := map[string]bool{}
	if services, err := c.client.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{}); err == nil {
		for _, s := range services.Items {
			if len(s.Spec.Selector) == 0 || !labels.SelectorFromSet(s.Spec.Selector).Matches(labels.Set(p.Labels)) {
				continue
			}
			reached[s.Name] = true
			var ports []string
			for _, port := range s.Spec.Ports {
				ports = append(ports, fmt.Sprintf("%d → %s", port.Port, port.TargetPort.String()))
			}
			add("Reached by", "service/"+s.Name, strings.Join(ports, ", "))
		}
	}
	if len(reached) > 0 {
		if ingresses, err := c.client.NetworkingV1().Ingresses(namespace).List(ctx, metav1.ListOptions{}); err == nil {
			for _, i := range ingresses.Items {
				for _, rule := range i.Spec.Rules {
					if rule.HTTP == nil {
						continue
					}
					for _, path := range rule.HTTP.Paths {
						if s := path.Backend.Service; s != nil && reached[s.Name] {
							add("Reached by", "ingress/"+i.Name, rule.Host+path.Path)
						}
					}
				}
			}
		}
	}

	for _, kind := range []struct {
		singular string
		names    []need
	}{{"configmap", configMapsOf(p)}, {"secret", secretsOf(p)}, {"persistentvolumeclaim", claimsOf(p)}} {
		if len(kind.names) == 0 {
			continue
		}
		at := slices.IndexFunc(Resources, func(r Resource) bool { return r.Singular == kind.singular })
		table, err := c.list(ctx, Resources[at], namespace, "") // names, never the contents
		for _, n := range kind.names {
			link := Link{Group: "Needs", Name: kind.singular + "/" + clean(n.name)}
			if err == nil && !n.optional && !slices.ContainsFunc(table.Rows, func(r Row) bool { return r.Name == n.name }) {
				link.Missing, link.Note = true, "does not exist"
			}
			links = append(links, link)
		}
	}
	return links, nil
}

type need struct {
	name     string
	optional bool
}

type needs []need

func (n *needs) add(name string, optional *bool) {
	may := optional != nil && *optional
	if name == "" {
		return
	}
	for i := range *n {
		if (*n)[i].name == name {
			(*n)[i].optional = (*n)[i].optional && may
			return
		}
	}
	*n = append(*n, need{name, may})
}

func containersIn(p *corev1.Pod) []corev1.Container {
	return slices.Concat(p.Spec.InitContainers, p.Spec.Containers)
}

func configMapsOf(p *corev1.Pod) []need {
	var n needs
	for _, v := range p.Spec.Volumes {
		if v.ConfigMap != nil {
			n.add(v.ConfigMap.Name, v.ConfigMap.Optional)
		}
		if v.Projected != nil {
			for _, s := range v.Projected.Sources {
				if s.ConfigMap != nil {
					n.add(s.ConfigMap.Name, s.ConfigMap.Optional)
				}
			}
		}
	}
	for _, c := range containersIn(p) {
		for _, e := range c.EnvFrom {
			if e.ConfigMapRef != nil {
				n.add(e.ConfigMapRef.Name, e.ConfigMapRef.Optional)
			}
		}
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.ConfigMapKeyRef != nil {
				n.add(e.ValueFrom.ConfigMapKeyRef.Name, e.ValueFrom.ConfigMapKeyRef.Optional)
			}
		}
	}
	return n
}

func secretsOf(p *corev1.Pod) []need {
	var n needs
	for _, v := range p.Spec.Volumes {
		if v.Secret != nil {
			n.add(v.Secret.SecretName, v.Secret.Optional)
		}
		if v.Projected != nil {
			for _, s := range v.Projected.Sources {
				if s.Secret != nil {
					n.add(s.Secret.Name, s.Secret.Optional)
				}
			}
		}
	}
	for _, s := range p.Spec.ImagePullSecrets {
		n.add(s.Name, nil)
	}
	for _, c := range containersIn(p) {
		for _, e := range c.EnvFrom {
			if e.SecretRef != nil {
				n.add(e.SecretRef.Name, e.SecretRef.Optional)
			}
		}
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
				n.add(e.ValueFrom.SecretKeyRef.Name, e.ValueFrom.SecretKeyRef.Optional)
			}
		}
	}
	return n
}

func claimsOf(p *corev1.Pod) []need {
	var n needs
	for _, v := range p.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			n.add(v.PersistentVolumeClaim.ClaimName, nil)
		}
	}
	return n
}
