package controller_test

import (
	"context"
	"testing"

	argorolloutv1alpha1 "github.com/argoproj/argo-rollouts/pkg/apis/rollouts/v1alpha1"
	"github.com/go-logr/logr/testr"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/stakater/Reloader/internal/pkg/controller"
	"github.com/stakater/Reloader/internal/pkg/reload"
	"github.com/stakater/Reloader/internal/pkg/testutil"
	"github.com/stakater/Reloader/internal/pkg/workload"
	"github.com/stakater/Reloader/pkg/config"
	"github.com/stakater/Reloader/pkg/matcher"
)

func TestUpdateWorkloadWithRetry_WorkloadTypes(t *testing.T) {
	tests := []struct {
		name         string
		object       runtime.Object
		workload     func(runtime.Object) workload.Workload
		resourceType matcher.ResourceType
		verify       func(t *testing.T, c client.Client)
	}{
		{
			name:   "Deployment",
			object: testutil.NewDeployment("test-deployment", "default", nil),
			workload: func(o runtime.Object) workload.Workload {
				return workload.NewDeploymentWorkload(o.(*appsv1.Deployment))
			},
			resourceType: matcher.ResourceTypeConfigMap,
			verify: func(t *testing.T, c client.Client) {
				var result appsv1.Deployment
				if err := c.Get(context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result); err != nil {
					t.Fatalf("Failed to get deployment: %v", err)
				}
				if result.Spec.Template.Annotations == nil {
					t.Fatal("Expected pod template annotations to be set")
				}
			},
		},
		{
			name:   "DaemonSet",
			object: testutil.NewDaemonSet("test-daemonset", "default", nil),
			workload: func(o runtime.Object) workload.Workload {
				return workload.NewDaemonSetWorkload(o.(*appsv1.DaemonSet))
			},
			resourceType: matcher.ResourceTypeSecret,
			verify: func(t *testing.T, c client.Client) {
				var result appsv1.DaemonSet
				if err := c.Get(context.Background(), types.NamespacedName{Name: "test-daemonset", Namespace: "default"}, &result); err != nil {
					t.Fatalf("Failed to get daemonset: %v", err)
				}
				if result.Spec.Template.Annotations == nil {
					t.Fatal("Expected pod template annotations to be set")
				}
			},
		},
		{
			name:   "StatefulSet",
			object: testutil.NewStatefulSet("test-statefulset", "default", nil),
			workload: func(o runtime.Object) workload.Workload {
				return workload.NewStatefulSetWorkload(o.(*appsv1.StatefulSet))
			},
			resourceType: matcher.ResourceTypeConfigMap,
			verify: func(t *testing.T, c client.Client) {
				var result appsv1.StatefulSet
				if err := c.Get(context.Background(), types.NamespacedName{Name: "test-statefulset", Namespace: "default"}, &result); err != nil {
					t.Fatalf("Failed to get statefulset: %v", err)
				}
				if result.Spec.Template.Annotations == nil {
					t.Fatal("Expected pod template annotations to be set")
				}
			},
		},
		{
			name:   "Job",
			object: testutil.NewJob("test-job", "default"),
			workload: func(o runtime.Object) workload.Workload {
				return workload.NewJobWorkload(o.(*batchv1.Job))
			},
			resourceType: matcher.ResourceTypeConfigMap,
			verify: func(t *testing.T, c client.Client) {
				var jobs batchv1.JobList
				if err := c.List(context.Background(), &jobs, client.InNamespace("default")); err != nil {
					t.Fatalf("Failed to list jobs: %v", err)
				}
				if len(jobs.Items) != 1 {
					t.Errorf("Expected 1 job (recreated), got %d", len(jobs.Items))
				}
			},
		},
		{
			name:   "CronJob",
			object: testutil.NewCronJob("test-cronjob", "default"),
			workload: func(o runtime.Object) workload.Workload {
				return workload.NewCronJobWorkload(o.(*batchv1.CronJob))
			},
			resourceType: matcher.ResourceTypeSecret,
			verify: func(t *testing.T, c client.Client) {
				var jobs batchv1.JobList
				if err := c.List(context.Background(), &jobs, client.InNamespace("default")); err != nil {
					t.Fatalf("Failed to list jobs: %v", err)
				}
				if len(jobs.Items) != 1 {
					t.Errorf("Expected 1 job from cronjob, got %d", len(jobs.Items))
				}
				if len(jobs.Items) > 0 && jobs.Items[0].Annotations["cronjob.kubernetes.io/instantiate"] != "manual" {
					t.Error("Expected job to have manual instantiate annotation")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				cfg := config.NewDefault()
				reloadService := reload.NewService(cfg, testr.New(t))

				fakeClient := fake.NewClientBuilder().
					WithScheme(testutil.NewScheme()).
					WithRuntimeObjects(tt.object).
					Build()

				wl := tt.workload(tt.object)

				updated, err := controller.UpdateWorkloadWithRetry(
					context.Background(),
					fakeClient,
					reloadService,
					nil, // no pause handler
					wl,
					"test-resource",
					tt.resourceType,
					"default",
					"abc123",
					false,
				)

				if err != nil {
					t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
				}
				if !updated {
					t.Error("Expected workload to be updated")
				}

				tt.verify(t, fakeClient)
			},
		)
	}
}

func TestUpdateWorkloadWithRetry_Strategies(t *testing.T) {
	tests := []struct {
		name     string
		strategy config.ReloadStrategy
		verify   func(t *testing.T, cfg *config.Config, result *appsv1.Deployment)
	}{
		{
			name:     "EnvVarStrategy",
			strategy: config.ReloadStrategyEnvVars,
			verify: func(t *testing.T, cfg *config.Config, result *appsv1.Deployment) {
				found := false
				for _, env := range result.Spec.Template.Spec.Containers[0].Env {
					if env.Name == "STAKATER_TEST_CM_CONFIGMAP" && env.Value == "abc123" {
						found = true
						break
					}
				}
				if !found {
					t.Error("Expected STAKATER_TEST_CM_CONFIGMAP env var to be set")
				}
			},
		},
		{
			name:     "AnnotationStrategy",
			strategy: config.ReloadStrategyAnnotations,
			verify: func(t *testing.T, cfg *config.Config, result *appsv1.Deployment) {
				if result.Spec.Template.Annotations == nil {
					t.Fatal("Expected pod template annotations to be set")
				}
				if _, ok := result.Spec.Template.Annotations[cfg.Annotations.LastReloadedFrom]; !ok {
					t.Errorf("Expected %s annotation to be set", cfg.Annotations.LastReloadedFrom)
				}
				for _, env := range result.Spec.Template.Spec.Containers[0].Env {
					if env.Name == "STAKATER_TEST_CM_CONFIGMAP" {
						t.Error("Annotation strategy should not add env vars")
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(
			tt.name, func(t *testing.T) {
				cfg := config.NewDefault()
				cfg.ReloadStrategy = tt.strategy
				reloadService := reload.NewService(cfg, testr.New(t))

				deployment := testutil.NewDeployment("test-deployment", "default", nil)
				fakeClient := fake.NewClientBuilder().
					WithScheme(testutil.NewScheme()).
					WithObjects(deployment).
					Build()

				wl := workload.NewDeploymentWorkload(deployment)

				updated, err := controller.UpdateWorkloadWithRetry(
					context.Background(),
					fakeClient,
					reloadService,
					nil, // no pause handler for this test
					wl,
					"test-cm",
					matcher.ResourceTypeConfigMap,
					"default",
					"abc123",
					false,
				)

				if err != nil {
					t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
				}
				if !updated {
					t.Error("Expected workload to be updated")
				}

				var result appsv1.Deployment
				if err := fakeClient.Get(
					context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
				); err != nil {
					t.Fatalf("Failed to get deployment: %v", err)
				}

				tt.verify(t, cfg, &result)
			},
		)
	}
}

func TestUpdateWorkloadWithRetry_NoUpdate(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))

	deployment := testutil.NewDeployment("test-deployment", "default", nil)
	deployment.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{
		{
			Name:  "STAKATER_TEST_CM_CONFIGMAP",
			Value: "abc123",
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		nil, // no pause handler
		wl,
		"test-cm",
		matcher.ResourceTypeConfigMap,
		"default",
		"abc123", // Same hash as already set
		false,
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if updated {
		t.Error("Expected workload NOT to be updated (same hash)")
	}
}

// TestUpdateWorkloadWithRetry_Rollout checks that restart sets only restartAt, because changing
// a pod template starts a new revision, and that the default strategy updates the Deployment in
// workloadRef and leaves the Rollout alone.
func TestUpdateWorkloadWithRetry_Rollout(t *testing.T) {
	tests := []struct {
		name            string
		rolloutStrategy string
		reloadStrategy  config.ReloadStrategy
		ownTemplate     bool
		conflict        bool
	}{
		{name: "restart", rolloutStrategy: "restart", reloadStrategy: config.ReloadStrategyAnnotations},
		{name: "restart with env vars", rolloutStrategy: "restart", reloadStrategy: config.ReloadStrategyEnvVars},
		{name: "restart after a conflict", rolloutStrategy: "restart", reloadStrategy: config.ReloadStrategyAnnotations, conflict: true},
		{name: "restart with its own template", rolloutStrategy: "restart", reloadStrategy: config.ReloadStrategyAnnotations, ownTemplate: true},
		{name: "restart with its own template and env vars", rolloutStrategy: "restart", reloadStrategy: config.ReloadStrategyEnvVars, ownTemplate: true},
		{name: "rollout", rolloutStrategy: "rollout", reloadStrategy: config.ReloadStrategyAnnotations},
		{name: "rollout with env vars", rolloutStrategy: "rollout", reloadStrategy: config.ReloadStrategyEnvVars},
		{name: "rollout after a conflict", rolloutStrategy: "rollout", reloadStrategy: config.ReloadStrategyEnvVars, conflict: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.NewDefault()
			cfg.ArgoRolloutsEnabled = true
			cfg.ReloadStrategy = tt.reloadStrategy

			deployment := testutil.NewDeploymentWithEnvFrom("app", "default", "", "test-secret")
			rollout := &argorolloutv1alpha1.Rollout{
				ObjectMeta: metav1.ObjectMeta{
					Name: "app", Namespace: "default",
					Annotations: map[string]string{cfg.Annotations.RolloutStrategy: tt.rolloutStrategy},
				},
			}
			if tt.ownTemplate {
				rollout.Spec.Template = *deployment.Spec.Template.DeepCopy()
			} else {
				rollout.Spec.WorkloadRef = &argorolloutv1alpha1.ObjectRef{APIVersion: "apps/v1", Kind: "Deployment", Name: "app"}
			}

			conflict := tt.conflict
			deps := newTestDeps(t, cfg, rollout.DeepCopy(), deployment.DeepCopy())
			c := deps.client.WithInterceptorFuncs(interceptor.Funcs{
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					if conflict {
						conflict = false
						return apierrors.NewConflict(schema.GroupResource{}, obj.GetName(), nil)
					}
					return c.Patch(ctx, obj, patch, opts...)
				},
			}).Build()

			for i, change := range []struct {
				hash string
				want bool
			}{
				{hash: "hash-1", want: true},
				{hash: "hash-1", want: false},
				{hash: "hash-2", want: true},
				{hash: "", want: true}, // deleted
				{hash: "", want: false},
			} {
				workloads, err := deps.registry.ListerFor(workload.KindArgoRollout)(t.Context(), c, "default")
				if err != nil {
					t.Fatalf("Failed to list rollouts: %v", err)
				}
				updated, err := controller.UpdateWorkloadWithRetry(
					t.Context(), c, deps.reloadService, nil, workloads[0],
					"test-secret", matcher.ResourceTypeSecret, "default", change.hash, true,
				)
				if err != nil {
					t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
				}
				if updated != change.want {
					t.Errorf("Change %d (hash %q): updated = %v, want %v", i, change.hash, updated, change.want)
				}
				if i > 0 {
					continue
				}

				var gotRollout argorolloutv1alpha1.Rollout
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(rollout), &gotRollout); err != nil {
					t.Fatalf("Failed to get rollout: %v", err)
				}
				var gotDeployment appsv1.Deployment
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(deployment), &gotDeployment); err != nil {
					t.Fatalf("Failed to get deployment: %v", err)
				}
				restart := tt.rolloutStrategy == "restart"
				if got := gotRollout.Spec.RestartAt != nil; got != restart {
					t.Errorf("restartAt set = %v, want %v", got, restart)
				}
				if !equality.Semantic.DeepEqual(gotRollout.Spec.Template, rollout.Spec.Template) {
					t.Errorf("Rollout pod template changed: %+v", gotRollout.Spec.Template)
				}
				if got := !equality.Semantic.DeepEqual(gotDeployment.Spec, deployment.Spec); got == restart {
					t.Errorf("Deployment changed = %v, want %v", got, !restart)
				}
			}
		})
	}
}

func TestResourceTypeKind(t *testing.T) {
	tests := []struct {
		resourceType matcher.ResourceType
		expectedKind string
	}{
		{matcher.ResourceTypeConfigMap, "ConfigMap"},
		{matcher.ResourceTypeSecret, "Secret"},
	}

	for _, tt := range tests {
		t.Run(
			string(tt.resourceType), func(t *testing.T) {
				if got := tt.resourceType.Kind(); got != tt.expectedKind {
					t.Errorf("ResourceType.Kind() = %v, want %v", got, tt.expectedKind)
				}
			},
		)
	}
}

func TestUpdateWorkloadWithRetry_PauseDeployment(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))
	pauseHandler := reload.NewPauseHandler(cfg)

	deployment := testutil.NewDeployment(
		"test-deployment", "default", map[string]string{
			"reloader.stakater.com/auto":                    "true",
			"deployment.reloader.stakater.com/pause-period": "5m",
		},
	)

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		pauseHandler,
		wl,
		"test-cm",
		matcher.ResourceTypeConfigMap,
		"default",
		"abc123",
		true,
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if !updated {
		t.Error("Expected workload to be updated")
	}

	var result appsv1.Deployment
	if err := fakeClient.Get(
		context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
	); err != nil {
		t.Fatalf("Failed to get deployment: %v", err)
	}

	if result.Spec.Template.Annotations == nil {
		t.Fatal("Expected pod template annotations to be set")
	}

	if !result.Spec.Paused {
		t.Error("Expected deployment to be paused (spec.Paused=true)")
	}

	pausedAt := result.Annotations[cfg.Annotations.PausedAt]
	if pausedAt == "" {
		t.Error("Expected paused-at annotation to be set")
	}
}

// TestUpdateWorkloadWithRetry_PauseWithExplicitAnnotation tests pause with explicit configmap annotation (no auto).
func TestUpdateWorkloadWithRetry_PauseWithExplicitAnnotation(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))
	pauseHandler := reload.NewPauseHandler(cfg)

	deployment := testutil.NewDeployment(
		"test-deployment", "default", map[string]string{
			cfg.Annotations.ConfigmapReload: "test-cm", // explicit, not auto
			cfg.Annotations.PausePeriod:     "5m",
		},
	)

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		pauseHandler,
		wl,
		"test-cm",
		matcher.ResourceTypeConfigMap,
		"default",
		"abc123",
		false, // NOT auto reload
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if !updated {
		t.Error("Expected workload to be updated")
	}

	var result appsv1.Deployment
	if err := fakeClient.Get(
		context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
	); err != nil {
		t.Fatalf("Failed to get deployment: %v", err)
	}

	if result.Spec.Template.Annotations == nil {
		t.Fatal("Expected pod template annotations to be set")
	}

	if !result.Spec.Paused {
		t.Error("Expected deployment to be paused (spec.Paused=true)")
	}

	pausedAt := result.Annotations[cfg.Annotations.PausedAt]
	if pausedAt == "" {
		t.Error("Expected paused-at annotation to be set")
	}
}

// TestUpdateWorkloadWithRetry_PauseWithSecretReload tests pause with Secret-triggered reload.
func TestUpdateWorkloadWithRetry_PauseWithSecretReload(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))
	pauseHandler := reload.NewPauseHandler(cfg)

	deployment := testutil.NewDeployment(
		"test-deployment", "default", map[string]string{
			cfg.Annotations.SecretReload: "test-secret", // explicit secret, not auto
			cfg.Annotations.PausePeriod:  "5m",
		},
	)

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		pauseHandler,
		wl,
		"test-secret",
		matcher.ResourceTypeSecret,
		"default",
		"abc123",
		false,
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if !updated {
		t.Error("Expected workload to be updated")
	}

	var result appsv1.Deployment
	if err := fakeClient.Get(
		context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
	); err != nil {
		t.Fatalf("Failed to get deployment: %v", err)
	}

	if !result.Spec.Paused {
		t.Error("Expected deployment to be paused (spec.Paused=true)")
	}

	pausedAt := result.Annotations[cfg.Annotations.PausedAt]
	if pausedAt == "" {
		t.Error("Expected paused-at annotation to be set")
	}
}

// TestUpdateWorkloadWithRetry_PauseWithAutoSecret tests pause with auto annotation + Secret change.
func TestUpdateWorkloadWithRetry_PauseWithAutoSecret(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))
	pauseHandler := reload.NewPauseHandler(cfg)

	deployment := testutil.NewDeployment(
		"test-deployment", "default", map[string]string{
			cfg.Annotations.Auto:        "true",
			cfg.Annotations.PausePeriod: "5m",
		},
	)

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		pauseHandler,
		wl,
		"test-secret",
		matcher.ResourceTypeSecret,
		"default",
		"abc123",
		true,
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if !updated {
		t.Error("Expected workload to be updated")
	}

	var result appsv1.Deployment
	if err := fakeClient.Get(
		context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
	); err != nil {
		t.Fatalf("Failed to get deployment: %v", err)
	}

	if !result.Spec.Paused {
		t.Error("Expected deployment to be paused (spec.Paused=true)")
	}
}

func TestUpdateWorkloadWithRetry_NoPauseWithoutAnnotation(t *testing.T) {
	cfg := config.NewDefault()
	reloadService := reload.NewService(cfg, testr.New(t))
	pauseHandler := reload.NewPauseHandler(cfg)

	deployment := testutil.NewDeployment(
		"test-deployment", "default", map[string]string{
			"reloader.stakater.com/auto": "true",
		},
	)

	fakeClient := fake.NewClientBuilder().
		WithScheme(testutil.NewScheme()).
		WithObjects(deployment).
		Build()

	wl := workload.NewDeploymentWorkload(deployment)

	updated, err := controller.UpdateWorkloadWithRetry(
		context.Background(),
		fakeClient,
		reloadService,
		pauseHandler,
		wl,
		"test-cm",
		matcher.ResourceTypeConfigMap,
		"default",
		"abc123",
		true,
	)

	if err != nil {
		t.Fatalf("UpdateWorkloadWithRetry failed: %v", err)
	}
	if !updated {
		t.Error("Expected workload to be updated")
	}

	var result appsv1.Deployment
	if err := fakeClient.Get(
		context.Background(), types.NamespacedName{Name: "test-deployment", Namespace: "default"}, &result,
	); err != nil {
		t.Fatalf("Failed to get deployment: %v", err)
	}

	if result.Spec.Paused {
		t.Error("Expected deployment NOT to be paused (no pause-period annotation)")
	}
}
