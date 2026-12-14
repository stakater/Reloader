package workload

import (
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/stakater/Reloader/internal/pkg/testutil"
)

func recreateJob(t *testing.T, job *batchv1.Job) *batchv1.Job {
	t.Helper()

	c := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(job.DeepCopy()).
		Build()

	updated, err := NewJobWorkload(job).PerformSpecialUpdate(t.Context(), c)
	if err != nil {
		t.Fatalf("PerformSpecialUpdate() error = %v", err)
	}
	if !updated {
		t.Fatal("PerformSpecialUpdate() = false, want true")
	}

	var recreated batchv1.Job
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(job), &recreated); err != nil {
		t.Fatalf("getting recreated job: %v", err)
	}
	return &recreated
}

func TestJobWorkload_PerformSpecialUpdate_GeneratedSelector(t *testing.T) {
	job := testutil.NewJob("test-job", "default")
	job.Spec.Selector = &metav1.LabelSelector{
		MatchLabels: map[string]string{batchv1.ControllerUidLabel: "old-uid"},
	}
	job.Spec.Template.Labels = map[string]string{
		"app":                      "test",
		batchv1.ControllerUidLabel: "old-uid",
		batchv1.JobNameLabel:       "test-job",
		"controller-uid":           "old-uid",
		"job-name":                 "test-job",
	}

	recreated := recreateJob(t, job)

	// The API server generates a new selector and labels for the new Job's UID.
	if recreated.Spec.Selector != nil {
		t.Errorf("Spec.Selector = %v, want nil", recreated.Spec.Selector)
	}
	want := map[string]string{"app": "test"}
	if len(recreated.Spec.Template.Labels) != len(want) || recreated.Spec.Template.Labels["app"] != "test" {
		t.Errorf("Spec.Template.Labels = %v, want %v", recreated.Spec.Template.Labels, want)
	}
}

func TestJobWorkload_PerformSpecialUpdate_ManualSelector(t *testing.T) {
	job := testutil.NewJob("test-job", "default")
	job.Spec.ManualSelector = ptr.To(true)
	job.Spec.Selector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"job-name": "test-job"},
	}
	job.Spec.Template.Labels = map[string]string{"job-name": "test-job"}

	recreated := recreateJob(t, job)

	// With manualSelector the API server does not generate a selector, so a Job
	// created without one is rejected, after the old one was already deleted.
	if recreated.Spec.Selector == nil || recreated.Spec.Selector.MatchLabels["job-name"] != "test-job" {
		t.Errorf("Spec.Selector = %v, want the original manual selector", recreated.Spec.Selector)
	}
	if recreated.Spec.Template.Labels["job-name"] != "test-job" {
		t.Errorf("Spec.Template.Labels = %v, want the labels matched by the manual selector", recreated.Spec.Template.Labels)
	}
}
