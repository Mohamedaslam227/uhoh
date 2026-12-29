package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pmezard/go-difflib/difflib"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"

	"github.com/Mohamedaslam227/uhoh/internal/classify"
	"github.com/Mohamedaslam227/uhoh/internal/tools"
)

// Change is something you want to do to the cluster. Nothing happens until Apply.
type Change struct {
	Title           string // such as "Restart deployment/web"
	Command         string // the same in kubectl
	Resource        Resource
	Namespace, Name string
	Delete          bool

	patch     map[string]any
	patchType types.PatchType
}

// Preview is what a change would do, worked out by the cluster itself.
type Preview struct {
	Diff     []string // lines starting with +, - or a space
	Warnings []string
	before   string
}

// CanRestart and CanScale say what makes sense for a resource.
func (r Resource) CanRestart() bool {
	return r.Path == "/apis/apps/v1" && slices.Contains([]string{"deployments", "statefulsets", "daemonsets"}, r.Name)
}

func (r Resource) CanScale() bool { return r.CanRestart() && r.Name != "daemonsets" }

// CanEdit is false for Secrets, because we never download their values.
func (r Resource) CanEdit() bool {
	return r.Path != "" && r.Name != Secrets.Name && r.Name != Events.Name && r.Name != Pods.Name
}

// newChange also takes the kubectl command, with %s for the object.
func newChange(what, command string, r Resource, namespace, name string) Change {
	object := r.Singular + "/" + name
	if namespace != "" {
		object += " -n " + namespace
	}
	return Change{Title: what + " " + r.Singular + "/" + name, Command: "kubectl " + strings.Replace(command, "%s", object, 1), Resource: r, Namespace: namespace, Name: name, patchType: types.StrategicMergePatchType}
}

func object(pairs ...any) map[string]any {
	o := map[string]any{}
	for i := 0; i < len(pairs); i += 2 {
		o[pairs[i].(string)] = pairs[i+1]
	}
	return o
}

// Restart replaces all pods, a few at a time, the same way kubectl does.
func Restart(r Resource, namespace, name string, now time.Time) Change {
	c := newChange("Restart", "rollout restart %s", r, namespace, name)
	c.patch = object("spec", object("template", object("metadata", object("annotations",
		object("kubectl.kubernetes.io/restartedAt", now.Format(time.RFC3339))))))
	return c
}

func Scale(r Resource, namespace, name string, copies int) Change {
	c := newChange(fmt.Sprintf("Scale to %d", copies), "scale %s --replicas="+fmt.Sprint(copies), r, namespace, name)
	c.patch = object("spec", object("replicas", copies))
	return c
}

func SetImage(r Resource, namespace, name, container, image string) Change {
	c := newChange("Change the image of", "set image %s "+container+"="+image, r, namespace, name)
	c.patch = object("spec", object("template", object("spec", object("containers", []any{object("name", container, "image", image)}))))
	return c
}

// Delete removes a pod. If something owns it, a new one starts.
func Delete(r Resource, namespace, name string) Change {
	c := newChange("Delete", "delete %s", r, namespace, name)
	c.Delete = true
	return c
}

// Edited turns the text you edited into a change with only the differences.
func Edited(r Resource, namespace, name, before, after string) (Change, error) {
	c := newChange("Edit", "edit %s", r, namespace, name)
	c.patchType = types.MergePatchType
	old, err := yaml.YAMLToJSON([]byte(before))
	if err != nil {
		return c, fmt.Errorf("read the original: %w", err)
	}
	edited, err := yaml.YAMLToJSONStrict([]byte(after))
	if err != nil {
		return c, fmt.Errorf("this is not correct YAML: %w", err)
	}
	patch, err := jsonpatch.CreateMergePatch(old, edited)
	if err != nil {
		return c, fmt.Errorf("compare the two versions: %w", err)
	}
	if err := json.Unmarshal(patch, &c.patch); err != nil {
		return c, fmt.Errorf("compare the two versions: %w", err)
	}
	if len(c.patch) == 0 {
		return c, ErrNoChange
	}
	meta, _ := c.patch["metadata"].(map[string]any)
	for _, field := range []string{"name", "namespace", "uid"} {
		if _, changed := meta[field]; changed {
			return c, fmt.Errorf("the %s can't be changed", field)
		}
	}
	return c, nil
}

// ErrNoChange means that you saved the text as it was.
var ErrNoChange = errors.New("nothing changed")

// RollBack prepares going back to an old version of a Deployment.
func (c *Cluster) RollBack(ctx context.Context, namespace, name string, revision int) (Change, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	change := newChange(fmt.Sprintf("Go back to revision %d of", revision), "rollout undo %s --to-revision="+fmt.Sprint(revision), Deployments, namespace, name)
	_, sets, err := c.versions(ctx, namespace, name)
	if err != nil {
		return change, err
	}
	for i := range sets {
		if sets[i].Annotations[revisionNote] != fmt.Sprint(revision) {
			continue
		}
		template := sets[i].Spec.Template
		delete(template.Labels, appsv1.DefaultDeploymentUniqueLabelKey) // Kubernetes adds its own
		data, err := json.Marshal(template)
		if err != nil {
			return change, err
		}
		var whole map[string]any
		if err := json.Unmarshal(data, &whole); err != nil {
			return change, err
		}
		whole["$patch"] = "replace" // not a mix of the old and the new version
		change.patch = object("spec", object("template", whole))
		return change, nil
	}
	return change, fmt.Errorf("revision %d no longer exists", revision)
}

// Images returns the image of each container in a workload.
func (c *Cluster) Images(ctx context.Context, r Resource, namespace, name string) ([][2]string, error) {
	current, err := c.get(ctx, r, namespace, name)
	if err != nil {
		return nil, err
	}
	return imagesIn(current), nil
}

func imagesIn(current map[string]any) [][2]string {
	at := func(o any, field string) any { m, _ := o.(map[string]any); return m[field] }
	containers, _ := at(at(at(at(current, "spec"), "template"), "spec"), "containers").([]any)
	var images [][2]string
	for _, container := range containers {
		name, _ := at(container, "name").(string)
		image, _ := at(container, "image").(string)
		images = append(images, [2]string{name, image})
	}
	return images
}

// Editable returns an object as text, without the parts that Kubernetes fills in.
func (c *Cluster) Editable(ctx context.Context, r Resource, namespace, name string) (string, error) {
	if !r.CanEdit() {
		return "", fmt.Errorf("%s can't be edited here", r.Name)
	}
	current, err := c.get(ctx, r, namespace, name)
	if err != nil {
		return "", err
	}
	return essential(current)
}

func (c *Cluster) get(ctx context.Context, r Resource, namespace, name string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	data, err := c.rest.Get().AbsPath(path(r, namespace, name)).SetHeader("Accept", "application/json").DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("get %s %s: %w", r.Singular, name, err)
	}
	return decode(data)
}

func decode(data []byte) (map[string]any, error) {
	var o map[string]any
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("read the answer: %w", err)
	}
	return o, nil
}

// essential leaves out what changes all the time by itself, so a difference
// always means that somebody changed something.
func essential(o map[string]any) (string, error) {
	data, err := json.Marshal(o)
	if err != nil {
		return "", err
	}
	copied, err := decode(data)
	if err != nil {
		return "", err
	}
	delete(copied, "status")
	if meta, ok := copied["metadata"].(map[string]any); ok {
		for _, field := range []string{"managedFields", "resourceVersion", "generation", "creationTimestamp", "uid"} {
			delete(meta, field)
		}
		if notes, ok := meta["annotations"].(map[string]any); ok {
			delete(notes, "kubectl.kubernetes.io/last-applied-configuration")
			delete(notes, revisionNote)
			if len(notes) == 0 {
				delete(meta, "annotations")
			}
		}
	}
	text, err := yaml.Marshal(copied)
	return string(text), err
}

// Preview asks the cluster what the change would do. The cluster checks it fully,
// but does not save it.
func (c *Cluster) Preview(ctx context.Context, change Change) (Preview, error) {
	current, err := c.get(ctx, change.Resource, change.Namespace, change.Name)
	if err != nil {
		return Preview{}, err
	}
	before, err := essential(current)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{before: before, Warnings: warnings(current, change)}
	if change.Delete {
		return p, nil
	}
	p.Warnings = append(p.Warnings, c.autoscaler(ctx, change)...)

	after, err := c.send(ctx, change, "", true)
	if err != nil {
		return Preview{}, err
	}
	text, err := essential(after)
	if err != nil {
		return Preview{}, err
	}
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: difflib.SplitLines(before), B: difflib.SplitLines(text), Context: 3})
	if err != nil {
		return Preview{}, err
	}
	if diff != "" {
		p.Diff = strings.Split(strings.TrimRight(diff, "\n"), "\n")
	}
	old := map[string]string{}
	for _, image := range imagesIn(current) {
		old[image[0]] = image[1]
	}
	for _, image := range imagesIn(after) {
		p.Warnings = append(p.Warnings, imageWarnings(old[image[0]], image[1])...)
	}
	return p, nil
}

// Apply does it, unless somebody changed the object since the preview.
func (c *Cluster) Apply(ctx context.Context, change Change, p Preview) error {
	current, err := c.get(ctx, change.Resource, change.Namespace, change.Name)
	if err != nil {
		return err
	}
	now, err := essential(current)
	if err != nil {
		return err
	}
	if change.Delete {
		uid, _ := current["metadata"].(map[string]any)["uid"].(string)
		return c.delete(ctx, change, uid)
	}
	if now != p.before {
		return errors.New("somebody changed this since you looked. Nothing was done, please look again")
	}
	version, _ := current["metadata"].(map[string]any)["resourceVersion"].(string)
	_, err = c.send(ctx, change, version, false)
	if apierrors.IsConflict(err) {
		return errors.New("somebody changed this at the same moment. Nothing was done, please look again")
	}
	return err
}

func (c *Cluster) send(ctx context.Context, change Change, version string, dryRun bool) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	body := change.patch
	if version != "" { // the cluster refuses if it has a newer version by now
		body = object()
		for k, v := range change.patch {
			body[k] = v
		}
		meta := object("resourceVersion", version)
		if old, ok := body["metadata"].(map[string]any); ok {
			for k, v := range old {
				meta[k] = v
			}
		}
		body["metadata"] = meta
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request := c.rest.Patch(change.patchType).AbsPath(path(change.Resource, change.Namespace, change.Name)).
		SetHeader("Accept", "application/json").Param("fieldManager", "uhoh").Body(data)
	if dryRun {
		request.Param("dryRun", metav1.DryRunAll)
	}
	answer, err := request.DoRaw(ctx)
	if err != nil {
		return nil, err
	}
	return decode(answer)
}

func (c *Cluster) delete(ctx context.Context, change Change, uid string) error {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	// Only this one, not a new pod that got the same name.
	id := types.UID(uid)
	options := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &id}}
	options.APIVersion, options.Kind = "v1", "DeleteOptions"
	data, err := json.Marshal(options)
	if err != nil {
		return err
	}
	return c.rest.Delete().AbsPath(path(change.Resource, change.Namespace, change.Name)).
		SetHeader("Content-Type", "application/json").Body(data).Do(ctx).Error()
}

// warnings says who might undo the change.
func warnings(current map[string]any, change Change) []string {
	data, _ := json.Marshal(current)
	var o metav1.PartialObjectMetadata
	if json.Unmarshal(data, &o) != nil {
		return nil
	}
	if change.Delete {
		if owner := metav1.GetControllerOf(&o); owner != nil {
			return []string{fmt.Sprintf("%s/%s will start a new one", strings.ToLower(owner.Kind), clean(owner.Name))}
		}
		return []string{"nothing owns it, so it will NOT come back"}
	}
	var found []string
	if owner := metav1.GetControllerOf(&o); owner != nil {
		found = append(found, fmt.Sprintf("%s/%s manages this and will probably undo your change", strings.ToLower(owner.Kind), clean(owner.Name)))
	}
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return o.Labels[n] != "" || o.Annotations[n] != "" })
	}
	switch {
	case has("argocd.argoproj.io/tracking-id", "argocd.argoproj.io/instance"):
		found = append(found, "Argo CD manages this and may undo your change. Change it in Git too")
	case has("kustomize.toolkit.fluxcd.io/name", "helm.toolkit.fluxcd.io/name"):
		found = append(found, "Flux manages this and may undo your change. Change it in Git too")
	case o.Labels["app.kubernetes.io/managed-by"] == "Helm" || has("meta.helm.sh/release-name"):
		found = append(found, "Helm manages this. The next helm upgrade may undo your change")
	}
	return found
}

// autoscaler warns when something else decides the number of copies.
func (c *Cluster) autoscaler(ctx context.Context, change Change) []string {
	spec, _ := change.patch["spec"].(map[string]any)
	if _, scales := spec["replicas"]; !scales {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	list, err := c.client.AutoscalingV2().HorizontalPodAutoscalers(change.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return []string{"I could not check for an autoscaler, which may change the number back"}
	}
	for _, h := range list.Items {
		if t := h.Spec.ScaleTargetRef; t.Name == change.Name && strings.EqualFold(t.Kind, change.Resource.Singular) {
			return []string{"the autoscaler " + h.Name + " decides the number of copies and will change it back"}
		}
	}
	return nil
}

// imageWarnings asks the tool in the image what can go wrong.
func imageWarnings(before, after string) []string {
	if t, ok := tools.Named(classify.Image(before)); ok && t.ImageWarning != nil {
		if warning := t.ImageWarning(before, after); warning != "" {
			return []string{warning}
		}
	}
	return nil
}
