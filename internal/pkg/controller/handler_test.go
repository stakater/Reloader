package controller_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/stakater/Reloader/internal/pkg/alerting"
	"github.com/stakater/Reloader/internal/pkg/controller"
	"github.com/stakater/Reloader/internal/pkg/testutil"
	"github.com/stakater/Reloader/pkg/config"
)

// recordingAlerter keeps every message it is asked to send.
type recordingAlerter struct {
	mu       sync.Mutex
	messages []alerting.AlertMessage
}

func (r *recordingAlerter) Send(_ context.Context, message alerting.AlertMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, message)
	return nil
}

// The alert sinks print the timestamp with a literal "UTC" label, so the
// handler has to hand them a UTC time even when the pod runs in another zone.
func TestReloadHandler_AlertTimestampIsUTC(t *testing.T) {
	original := time.Local
	time.Local = time.FixedZone("TEST", 5*60*60)
	t.Cleanup(func() { time.Local = original })

	cfg := config.NewDefault()
	cm := testutil.NewConfigMap("test-cm", "default")
	deployment := testutil.NewDeployment("test-deployment", "default", map[string]string{
		cfg.Annotations.ConfigmapReload: "test-cm",
	})
	deps := newTestDeps(t, cfg, cm, deployment)
	alerter := &recordingAlerter{}

	reconciler := controller.NewConfigMapReconciler(
		deps.client.Build(),
		deps.log,
		deps.cfg,
		deps.reloadService,
		deps.registry,
		deps.collectors,
		deps.eventRecorder,
		deps.webhookClient,
		alerter,
		nil,
		nil,
	)
	assertReconcileSuccess(t, reconciler, reconcileRequest("test-cm", "default"))

	if len(alerter.messages) != 1 {
		t.Fatalf("got %d alerts, want 1", len(alerter.messages))
	}
	if got := alerter.messages[0].Timestamp.Location(); got != time.UTC {
		t.Errorf("alert timestamp location = %v, want UTC", got)
	}
}

// failingClient makes the updates that fail matches return errAPI until recovered is set.
type failingClient struct {
	recovered bool
	err       error // errAPI by default
	fail      func(obj client.Object) bool
}

var errAPI = apierrors.NewInternalError(errors.New("failed calling webhook"))

func (f *failingClient) error() error {
	if f.err != nil {
		return f.err
	}
	return errAPI
}

func (f *failingClient) funcs() interceptor.Funcs {
	return interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if !f.recovered && f.fail(obj) {
				return f.error()
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if !f.recovered && f.fail(obj) {
				return f.error()
			}
			return c.Create(ctx, obj, opts...)
		},
	}
}

func newFailingReconciler(t *testing.T, cfg *config.Config, f *failingClient, objects ...runtime.Object) (*controller.ConfigMapReconciler, client.Client) {
	t.Helper()
	deps := newTestDeps(t, cfg, objects...)
	c := deps.client.WithInterceptorFuncs(f.funcs()).Build()
	return controller.NewConfigMapReconciler(
		c, deps.log, deps.cfg, deps.reloadService, deps.registry, deps.collectors,
		deps.eventRecorder, deps.webhookClient, deps.alerter, nil, nil,
	), c
}

func reloadMarker(t *testing.T, c client.Client, cfg *config.Config, name string) string {
	t.Helper()
	var d appsv1.Deployment
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: name}, &d); err != nil {
		t.Fatalf("get Deployment %s: %v", name, err)
	}
	return d.Spec.Template.Annotations[cfg.Annotations.LastReloadedFrom]
}

func countJobs(t *testing.T, c client.Client) int {
	t.Helper()
	var jobs batchv1.JobList
	if err := c.List(context.Background(), &jobs); err != nil {
		t.Fatalf("list Jobs: %v", err)
	}
	return len(jobs.Items)
}

func TestReloadHandler_RetriesOnlyFailedWorkloads(t *testing.T) {
	for _, strategy := range []config.ReloadStrategy{config.ReloadStrategyEnvVars, config.ReloadStrategyAnnotations} {
		t.Run(string(strategy), func(t *testing.T) {
			cfg := config.NewDefault()
			cfg.ReloadStrategy = strategy
			uses := map[string]string{cfg.Annotations.ConfigmapReload: "test-cm"}
			cronJob := testutil.NewCronJob("report", "default")
			cronJob.Annotations = uses
			cm := testutil.NewConfigMap("test-cm", "default")

			f := &failingClient{fail: func(obj client.Object) bool { return obj.GetName() == "api" }}
			reconciler, c := newFailingReconciler(t, cfg, f, cm, cronJob,
				testutil.NewDeployment("api", "default", uses),
				testutil.NewDeployment("worker", "default", uses),
			)
			req := reconcileRequest("test-cm", "default")

			for range 2 {
				if _, err := reconciler.Reconcile(context.Background(), req); !errors.Is(err, errAPI) {
					t.Fatalf("Reconcile error = %v, want the update error so that the change is requeued", err)
				}
			}
			if reloadMarker(t, c, cfg, "api") != "" {
				t.Fatal("api was reloaded while its updates fail")
			}
			worker := reloadMarker(t, c, cfg, "worker")
			if worker == "" {
				t.Fatal("worker was not reloaded because api failed")
			}

			f.recovered = true
			assertReconcileSuccess(t, reconciler, req)
			if reloadMarker(t, c, cfg, "api") == "" {
				t.Error("api was not reloaded by the retry")
			}
			if got := reloadMarker(t, c, cfg, "worker"); got != worker {
				t.Errorf("worker was reloaded again: %s, was %s", got, worker)
			}
			if got := countJobs(t, c); got != 1 {
				t.Errorf("CronJob started %d Jobs for one change, want 1", got)
			}
		})
	}
}

// A new version of the resource has to reach every workload, not only those that failed before.
func TestReloadHandler_NewChangeAfterFailureReloadsAll(t *testing.T) {
	cfg := config.NewDefault()
	uses := map[string]string{cfg.Annotations.ConfigmapReload: "test-cm"}
	cronJob := testutil.NewCronJob("report", "default")
	cronJob.Annotations = uses
	cm := testutil.NewConfigMap("test-cm", "default")

	f := &failingClient{fail: func(obj client.Object) bool { return obj.GetName() == "api" }}
	reconciler, c := newFailingReconciler(t, cfg, f, cm, cronJob, testutil.NewDeployment("api", "default", uses))
	req := reconcileRequest("test-cm", "default")
	if _, err := reconciler.Reconcile(context.Background(), req); err == nil {
		t.Fatal("Reconcile succeeded, want the update error")
	}

	var current corev1.ConfigMap
	if err := c.Get(context.Background(), req.NamespacedName, &current); err != nil {
		t.Fatal(err)
	}
	current.Data = map[string]string{"key": "changed again"}
	if err := c.Update(context.Background(), &current); err != nil {
		t.Fatal(err)
	}
	f.recovered = true
	assertReconcileSuccess(t, reconciler, req)

	if reloadMarker(t, c, cfg, "api") == "" {
		t.Error("api was not reloaded")
	}
	if got := countJobs(t, c); got != 2 {
		t.Errorf("CronJob started %d Jobs for two changes, want 2", got)
	}
}

func TestReloadHandler_RetriesFailedCronJob(t *testing.T) {
	cfg := config.NewDefault()
	cronJob := testutil.NewCronJob("report", "default")
	cronJob.Annotations = map[string]string{cfg.Annotations.ConfigmapReload: "test-cm"}

	f := &failingClient{fail: func(obj client.Object) bool { _, ok := obj.(*batchv1.Job); return ok }}
	reconciler, c := newFailingReconciler(t, cfg, f, testutil.NewConfigMap("test-cm", "default"), cronJob)
	req := reconcileRequest("test-cm", "default")
	if _, err := reconciler.Reconcile(context.Background(), req); !errors.Is(err, errAPI) {
		t.Fatalf("Reconcile error = %v, want the create error", err)
	}
	f.recovered = true
	assertReconcileSuccess(t, reconciler, req)
	if got := countJobs(t, c); got != 1 {
		t.Errorf("CronJob started %d Jobs, want 1", got)
	}
}

// When the answer to the create is lost, the Job may exist, so it must not be created again.
func TestReloadHandler_DoesNotRetryAmbiguousJobCreate(t *testing.T) {
	for name, lost := range map[string]error{
		"timeout":         apierrors.NewTimeoutError("request timed out", 1),
		"server timeout":  apierrors.NewServerTimeout(batchv1.Resource("jobs"), "create", 1),
		"proxy error":     apierrors.NewGenericServerResponse(502, "post", batchv1.Resource("jobs"), "", "bad gateway", 0, true),
		"connection lost": errors.New("connection reset by peer"),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config.NewDefault()
			cronJob := testutil.NewCronJob("report", "default")
			cronJob.Annotations = map[string]string{cfg.Annotations.ConfigmapReload: "test-cm"}
			job := testutil.NewJob("migrate", "default")
			job.Annotations = cronJob.Annotations
			f := &failingClient{err: lost, fail: func(client.Object) bool { return true }}
			reconciler, _ := newFailingReconciler(t, cfg, f, testutil.NewConfigMap("test-cm", "default"), cronJob, job)
			assertReconcileSuccess(t, reconciler, reconcileRequest("test-cm", "default"))
		})
	}
}

// With no container there is nowhere to put the env var, so a retry cannot help.
func TestReloadHandler_DoesNotRetryWorkloadWithoutContainers(t *testing.T) {
	cfg := config.NewDefault()
	deployment := testutil.NewDeployment("api", "default", map[string]string{cfg.Annotations.ConfigmapReload: "test-cm"})
	deployment.Spec.Template.Spec.Containers = nil

	reconciler := newConfigMapReconciler(t, cfg, testutil.NewConfigMap("test-cm", "default"), deployment)
	assertReconcileSuccess(t, reconciler, reconcileRequest("test-cm", "default"))
}
