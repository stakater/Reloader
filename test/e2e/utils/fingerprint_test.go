package utils

import (
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func template(annotations map[string]string, containers, initContainers []corev1.Container) *corev1.PodTemplateSpec {
	return &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Annotations: annotations},
		Spec:       corev1.PodSpec{Containers: containers, InitContainers: initContainers},
	}
}

func container(name string, env ...corev1.EnvVar) corev1.Container {
	return corev1.Container{Name: name, Env: env}
}

func env(name, value string) corev1.EnvVar {
	return corev1.EnvVar{Name: name, Value: value}
}

// The fingerprint must change for every way Reloader reloads a workload, under either
// strategy, and must not change for anything else on the pod template.
func TestPodTemplateFingerprint(t *testing.T) {
	base := template(
		map[string]string{"app": "x", AnnotationLastReloadedFrom: "a"},
		[]corev1.Container{container("main", env("STAKATER_CM_CONFIGMAP", "h1"), env("LOG", "info"))},
		[]corev1.Container{container("init", env("STAKATER_S_SECRET", "h2"))},
	)

	tests := []struct {
		name    string
		other   *corev1.PodTemplateSpec
		changed bool
	}{
		{
			name:    "identical template",
			other:   base.DeepCopy(),
			changed: false,
		},
		{
			name: "reload annotation value changes (annotations strategy)",
			other: template(
				map[string]string{"app": "x", AnnotationLastReloadedFrom: "b"},
				base.Spec.Containers, base.Spec.InitContainers),
			changed: true,
		},
		{
			name: "reload annotation appears",
			other: template(
				map[string]string{"app": "x", AnnotationLastReloadedFrom: "a", "reloader.stakater.com/other": "1"},
				base.Spec.Containers, base.Spec.InitContainers),
			changed: true,
		},
		{
			name: "STAKATER_ env var value changes (env-vars strategy)",
			other: template(base.Annotations,
				[]corev1.Container{container("main", env("STAKATER_CM_CONFIGMAP", "h9"), env("LOG", "info"))},
				base.Spec.InitContainers),
			changed: true,
		},
		{
			name: "STAKATER_ env var appears",
			other: template(base.Annotations,
				[]corev1.Container{container("main", env("STAKATER_CM_CONFIGMAP", "h1"), env("LOG", "info"), env("STAKATER_NEW_SECRET", "h3"))},
				base.Spec.InitContainers),
			changed: true,
		},
		{
			name: "STAKATER_ env var on an init container changes",
			other: template(base.Annotations, base.Spec.Containers,
				[]corev1.Container{container("init", env("STAKATER_S_SECRET", "h9"))}),
			changed: true,
		},
		{
			name: "non-Reloader annotation changes",
			other: template(
				map[string]string{"app": "y", AnnotationLastReloadedFrom: "a"},
				base.Spec.Containers, base.Spec.InitContainers),
			changed: false,
		},
		{
			name: "non-STAKATER env var changes",
			other: template(base.Annotations,
				[]corev1.Container{container("main", env("STAKATER_CM_CONFIGMAP", "h1"), env("LOG", "debug"))},
				base.Spec.InitContainers),
			changed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := podTemplateFingerprint(tt.other) != podTemplateFingerprint(base)
			if got != tt.changed {
				t.Errorf("changed = %v, want %v\nbase:  %q\nother: %q",
					got, tt.changed, podTemplateFingerprint(base), podTemplateFingerprint(tt.other))
			}
		})
	}
}

func TestPodTemplateFingerprintIsOrderIndependent(t *testing.T) {
	a := template(map[string]string{"reloader.stakater.com/a": "1", "reloader.stakater.com/b": "2"},
		[]corev1.Container{container("c", env("STAKATER_A", "1"), env("STAKATER_B", "2"))}, nil)
	b := template(map[string]string{"reloader.stakater.com/b": "2", "reloader.stakater.com/a": "1"},
		[]corev1.Container{container("c", env("STAKATER_B", "2"), env("STAKATER_A", "1"))}, nil)
	if podTemplateFingerprint(a) != podTemplateFingerprint(b) {
		t.Errorf("fingerprint depends on order: %q vs %q", podTemplateFingerprint(a), podTemplateFingerprint(b))
	}
}

func cronJobOwned(name, cronJob string, manual bool) batchv1.Job {
	job := batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name:            name,
		OwnerReferences: []metav1.OwnerReference{{Kind: "CronJob", Name: cronJob}},
	}}
	if manual {
		job.Annotations = map[string]string{"cronjob.kubernetes.io/instantiate": "manual"}
	}
	return job
}

// A CronJob is reloaded by creating a Job from it. Scheduled runs (no instantiate
// annotation) and Jobs of other CronJobs must not count.
func TestTriggeredJobNames(t *testing.T) {
	jobs := []batchv1.Job{
		cronJobOwned("cj-b", "cj", true),
		cronJobOwned("cj-scheduled", "cj", false),
		cronJobOwned("other-a", "other", true),
		cronJobOwned("cj-a", "cj", true),
		{ObjectMeta: metav1.ObjectMeta{Name: "standalone"}},
	}

	got := triggeredJobNames("cj", jobs)
	want := []string{"cj-a", "cj-b"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
