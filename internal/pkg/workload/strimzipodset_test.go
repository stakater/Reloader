package workload

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/stakater/Reloader/internal/pkg/workload/strimzipodset"
)

func TestStrimziPodSetRollsByAnnotation(t *testing.T) {
	podSet := &strimzipodset.PodSet{}
	podSet.Name = "kafka"
	podSet.Spec.Pods = []strimzipodset.PodSetPod{{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "kafka",
			Env:  []corev1.EnvVar{{Name: "CERT", Value: "old"}},
		}}},
	}}
	workload := NewStrimziPodSetWorkload(podSet)
	workload.SetPodTemplateAnnotation("reloader.stakater.com/last-reloaded-from", "secret:tls")
	recorder := &patchRecorder{}

	if err := workload.Update(context.Background(), recorder); err != nil {
		t.Fatalf("update: %v", err)
	}
	if recorder.patched == nil {
		t.Fatal("nothing was patched")
	}
	annotations := recorder.patched.GetAnnotations()
	if annotations[strimzipodset.ManualRollingUpdateAnnotation] != "true" {
		t.Fatalf("rolling annotation = %q, want true", annotations[strimzipodset.ManualRollingUpdateAnnotation])
	}
	if annotations["reloader.stakater.com/last-reloaded-from"] != "secret:tls" {
		t.Fatalf("reload annotation = %q", annotations["reloader.stakater.com/last-reloaded-from"])
	}
	if workload.Kind() != KindStrimziPodSet {
		t.Fatalf("kind = %s", workload.Kind())
	}
	if len(workload.GetContainers()) != 1 || workload.GetContainers()[0].Env[0].Value != "old" {
		t.Fatal("patch changed the pod template")
	}
}

func TestStrimziPodSetMatchesAnyPod(t *testing.T) {
	podSet := &strimzipodset.PodSet{}
	podSet.Spec.Pods = []strimzipodset.PodSetPod{
		{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "kafka"}}}},
		{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
			Name:         "cert",
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "cluster-ca"}},
		}}}},
	}
	workload := NewStrimziPodSetWorkload(podSet)

	if workload.UsesSecret("cluster-ca") != true {
		t.Fatal("secret on a later pod was not matched")
	}
	if workload.UsesSecret("missing") {
		t.Fatal("matched a secret no pod uses")
	}
}

func TestStrimziPodSetHiddenUnlessEnabled(t *testing.T) {
	if NewRegistry(RegistryOptions{}).ListerFor(KindStrimziPodSet) != nil {
		t.Fatal("listed while disabled")
	}
	if NewRegistry(RegistryOptions{StrimziPodSetEnabled: true}).ListerFor(KindStrimziPodSet) == nil {
		t.Fatal("missing while enabled")
	}
}

// patchRecorder records the object a workload patches.
type patchRecorder struct {
	client.Client
	patched client.Object
}

func (p *patchRecorder) Patch(_ context.Context, obj client.Object, _ client.Patch, _ ...client.PatchOption) error {
	p.patched = obj.DeepCopyObject().(client.Object)
	return nil
}
