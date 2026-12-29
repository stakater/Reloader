// Package strimzipodset describes the part of a Strimzi PodSet that Reloader
// needs. It is not a client for Strimzi: it only lets Reloader read the pods
// and ask the operator to roll them.
package strimzipodset

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// Group is the API group of a Strimzi PodSet.
	Group = "core.strimzi.io"
	// Version is the API version Reloader watches. Strimzi still serves
	// v1beta2, including on clusters whose storage version has moved to v1.
	Version = "v1beta2"
)

// ManualRollingUpdateAnnotation asks the Strimzi operator to roll the pods.
// The operator deletes the annotation once the roll has finished.
const ManualRollingUpdateAnnotation = "strimzi.io/manual-rolling-update"

var (
	// SchemeGroupVersion is the group and version of the PodSet resource.
	SchemeGroupVersion = schema.GroupVersion{Group: Group, Version: Version}
	schemeBuilder      = runtime.NewSchemeBuilder(addKnownTypes)
	// AddToScheme registers the PodSet types.
	AddToScheme = schemeBuilder.AddToScheme
)

// PodSet is the slice of a Strimzi PodSet that Reloader reads and updates.
type PodSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              PodSetSpec `json:"spec,omitempty"`
}

// PodSetSpec holds the pods managed by the PodSet.
type PodSetSpec struct {
	Pods []PodSetPod `json:"pods,omitempty"`
}

// PodSetPod is one pod of the set. Strimzi stores each as an unstructured
// object with the same shape as a Pod, so only the fields Reloader matches
// against are decoded.
type PodSetPod struct {
	Metadata podMeta        `json:"metadata,omitempty"`
	Spec     corev1.PodSpec `json:"spec,omitempty"`
}

type podMeta struct {
	Annotations map[string]string `json:"annotations,omitempty"`
}

// PodSetList is a list of PodSets.
type PodSetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []PodSet `json:"items"`
}

// PodTemplate returns the pod at index as a template. The result is a copy,
// so matching a secret never changes the object that gets patched back.
func (p *PodSet) PodTemplate(index int) *corev1.PodTemplateSpec {
	if index < 0 || index >= len(p.Spec.Pods) {
		return nil
	}
	pod := p.Spec.Pods[index]
	return &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Annotations: pod.Metadata.Annotations},
		Spec:       *pod.Spec.DeepCopy(),
	}
}

// DeepCopyObject returns a copy as a runtime.Object.
func (p *PodSet) DeepCopyObject() runtime.Object {
	if p == nil {
		return nil
	}
	out := &PodSet{}
	p.DeepCopyInto(out)
	return out
}

// DeepCopyInto copies the receiver into out.
func (p *PodSet) DeepCopyInto(out *PodSet) {
	*out = *p
	out.ObjectMeta = *p.ObjectMeta.DeepCopy()
	if p.Spec.Pods == nil {
		return
	}
	out.Spec.Pods = make([]PodSetPod, len(p.Spec.Pods))
	for i := range p.Spec.Pods {
		p.Spec.Pods[i].DeepCopyInto(&out.Spec.Pods[i])
	}
}

// DeepCopyInto copies the pod into out.
func (p *PodSetPod) DeepCopyInto(out *PodSetPod) {
	*out = *p
	if p.Metadata.Annotations != nil {
		out.Metadata.Annotations = make(map[string]string, len(p.Metadata.Annotations))
		for k, v := range p.Metadata.Annotations {
			out.Metadata.Annotations[k] = v
		}
	}
	p.Spec.DeepCopyInto(&out.Spec)
}

// DeepCopyObject returns a copy of the list.
func (l *PodSetList) DeepCopyObject() runtime.Object {
	if l == nil {
		return nil
	}
	out := &PodSetList{ListMeta: *l.ListMeta.DeepCopy()}
	out.Items = make([]PodSet, len(l.Items))
	for i := range l.Items {
		l.Items[i].DeepCopyInto(&out.Items[i])
	}
	return out
}

// MarshalJSON omits pods from the wire form. Reloader only ever adds the
// rolling annotation, and a merge patch must not resend the pod template:
// Strimzi does not roll when the template changes.
func (s PodSetSpec) MarshalJSON() ([]byte, error) {
	return []byte("{}"), nil
}

// UnmarshalJSON decodes the pod template and drops every other spec field.
func (s *PodSetSpec) UnmarshalJSON(data []byte) error {
	var raw struct {
		Pods []PodSetPod `json:"pods,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Pods = raw.Pods
	return nil
}

func addKnownTypes(scheme *runtime.Scheme) error {
	// The Go types are named PodSet, but the CRD kind is StrimziPodSet.
	scheme.AddKnownTypeWithName(SchemeGroupVersion.WithKind("StrimziPodSet"), &PodSet{})
	scheme.AddKnownTypeWithName(SchemeGroupVersion.WithKind("StrimziPodSetList"), &PodSetList{})
	metav1.AddToGroupVersion(scheme, SchemeGroupVersion)
	return nil
}

// GetObjectKind returns the schema type so the client can set the kind.
func (p *PodSet) GetObjectKind() schema.ObjectKind {
	return &p.TypeMeta
}

// GetObjectKind returns the schema type of the list.
func (l *PodSetList) GetObjectKind() schema.ObjectKind {
	return &l.TypeMeta
}
