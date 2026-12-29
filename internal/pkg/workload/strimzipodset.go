package workload

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/stakater/Reloader/internal/pkg/workload/strimzipodset"
)

// strimziPodSetAccessor reads the first pod of the set. The workload checks
// every pod itself, because a PodSet can hold more than one.
type strimziPodSetAccessor struct {
	podSet *strimzipodset.PodSet
}

func (a *strimziPodSetAccessor) GetPodTemplateSpec() *corev1.PodTemplateSpec {
	return a.podSet.PodTemplate(0)
}

func (a *strimziPodSetAccessor) GetObjectMeta() *metav1.ObjectMeta {
	return &a.podSet.ObjectMeta
}

// StrimziPodSetWorkload wraps a Strimzi PodSet.
type StrimziPodSetWorkload struct {
	*BaseWorkload[*strimzipodset.PodSet]
}

// NewStrimziPodSetWorkload wraps a PodSet.
func NewStrimziPodSetWorkload(p *strimzipodset.PodSet) *StrimziPodSetWorkload {
	original := p.DeepCopyObject().(*strimzipodset.PodSet)
	return &StrimziPodSetWorkload{
		BaseWorkload: NewBaseWorkload(p, original, &strimziPodSetAccessor{podSet: p}, KindStrimziPodSet),
	}
}

var _ Workload = (*StrimziPodSetWorkload)(nil)

// GetPodTemplateAnnotations returns the PodSet annotations. The reload hash is
// recorded there: writing it into the pod template would not roll anything.
func (w *StrimziPodSetWorkload) GetPodTemplateAnnotations() map[string]string {
	annotations := w.Object().GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
		w.Object().SetAnnotations(annotations)
	}
	return annotations
}

// SetPodTemplateAnnotation records the reload on the PodSet itself.
func (w *StrimziPodSetWorkload) SetPodTemplateAnnotation(key, value string) {
	w.GetPodTemplateAnnotations()[key] = value
}

// SetContainers is a no-op. A PodSet does not roll when its pod template
// changes, so an env var written there would never restart the pods.
func (w *StrimziPodSetWorkload) SetContainers(_ []corev1.Container) {}

// SetInitContainers is a no-op, for the same reason as SetContainers.
func (w *StrimziPodSetWorkload) SetInitContainers(_ []corev1.Container) {}

// GetContainers returns the containers of every pod in the set. The slice is a
// copy: SetContainers drops it, because a PodSet does not roll on a template
// change.
func (w *StrimziPodSetWorkload) GetContainers() []corev1.Container {
	var containers []corev1.Container
	for i := range w.Object().Spec.Pods {
		containers = append(containers, w.Object().Spec.Pods[i].Spec.Containers...)
	}
	return containers
}

// GetInitContainers returns the init containers of every pod in the set.
func (w *StrimziPodSetWorkload) GetInitContainers() []corev1.Container {
	var containers []corev1.Container
	for i := range w.Object().Spec.Pods {
		containers = append(containers, w.Object().Spec.Pods[i].Spec.InitContainers...)
	}
	return containers
}

// UsesConfigMap reports whether any pod in the set references the ConfigMap.
func (w *StrimziPodSetWorkload) UsesConfigMap(name string) bool {
	for i := range w.Object().Spec.Pods {
		if SpecUsesConfigMap(&w.Object().Spec.Pods[i].Spec, name) {
			return true
		}
	}
	return false
}

// UsesSecret reports whether any pod in the set references the Secret.
func (w *StrimziPodSetWorkload) UsesSecret(name string) bool {
	for i := range w.Object().Spec.Pods {
		if SpecUsesSecret(&w.Object().Spec.Pods[i].Spec, name) {
			return true
		}
	}
	return false
}

// Update sets the annotation that makes Strimzi roll the pods. The pod
// template is left alone: the operator does not roll when it changes, and it
// clears the annotation after the roll.
func (w *StrimziPodSetWorkload) Update(ctx context.Context, c client.Client) error {
	annotations := w.Object().GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[strimzipodset.ManualRollingUpdateAnnotation] = "true"
	w.Object().SetAnnotations(annotations)
	return c.Patch(ctx, w.Object(), client.MergeFrom(w.Original()), client.FieldOwner(FieldManager))
}

// DeepCopy returns a copy of the workload.
func (w *StrimziPodSetWorkload) DeepCopy() Workload {
	return NewStrimziPodSetWorkload(w.Object().DeepCopyObject().(*strimzipodset.PodSet))
}
