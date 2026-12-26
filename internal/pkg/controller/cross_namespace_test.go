package controller_test

import (
	"context"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/stakater/Reloader/internal/pkg/controller"
	"github.com/stakater/Reloader/internal/pkg/testutil"
	"github.com/stakater/Reloader/pkg/config"
)

// A ConfigMap in other-namespace changes. Deployments in "test", "blocked" and
// other-namespace itself reference it; the test checks which ones are reloaded.
func TestConfigMapReconciler_CrossNamespace(t *testing.T) {
	allNamespaces := []string{"blocked", "other-namespace", "test"}

	tests := []struct {
		name    string
		allowed string
		// selected is the namespace-selector result; nil means no selector is set.
		selected []string
		deleted  bool
		setup    func(cfg *config.Config)
		want     []string
	}{
		{name: "not opted in", want: []string{"other-namespace"}},
		{name: "one namespace allowed", allowed: "test", want: []string{"other-namespace", "test"}},
		{name: "all allowed", allowed: "*", want: allNamespaces},
		{name: "workload namespace ignored", allowed: "*", setup: func(cfg *config.Config) { cfg.IgnoredNamespaces = []string{"blocked"} }, want: []string{"other-namespace", "test"}},
		{name: "resource namespace ignored", allowed: "*", setup: func(cfg *config.Config) { cfg.IgnoredNamespaces = []string{"other-namespace"} }},
		{name: "workload namespace not selected", allowed: "*", selected: []string{"other-namespace", "test"}, want: []string{"other-namespace", "test"}},
		{name: "resource namespace not selected", allowed: "*", selected: []string{"blocked", "test"}},
		// The opt-in is gone with the object, so a delete never crosses namespaces.
		{name: "deleted resource", deleted: true, setup: func(cfg *config.Config) { cfg.ReloadOnDelete = true }, want: []string{"other-namespace"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			cfg := config.NewDefault()
			if tt.setup != nil {
				tt.setup(cfg)
			}

			var objects []runtime.Object
			if !tt.deleted {
				annotations := map[string]string{}
				if tt.allowed != "" {
					annotations[cfg.Annotations.AllowedNamespaces] = tt.allowed
				}
				objects = append(objects, testutil.NewConfigMapWithAnnotations("shared-config", "other-namespace", annotations))
			}
			for _, ns := range allNamespaces {
				ref := "other-namespace/shared-config"
				if ns == "other-namespace" {
					ref = "shared-config"
				}
				d := testutil.NewDeployment("app", ns, map[string]string{cfg.Annotations.ConfigmapReload: ref})
				if tt.deleted {
					// The env-vars strategy reloads on delete by removing its variable.
					name := "STAKATER_OTHER_NAMESPACE__SHARED_CONFIG_CONFIGMAP"
					if ns == "other-namespace" {
						name = "STAKATER_SHARED_CONFIG_CONFIGMAP"
					}
					container := &d.Spec.Template.Spec.Containers[0]
					container.Env = append(container.Env, corev1.EnvVar{Name: name, Value: "old"})
				}
				objects = append(objects, d)
			}

			var nsCache *controller.NamespaceCache
			if tt.selected != nil {
				nsCache = controller.NewNamespaceCache(true)
				for _, ns := range tt.selected {
					nsCache.Add(ns)
				}
			}

			deps := newTestDeps(t, cfg, objects...)
			c := deps.client.Build()
			reconciler := controller.NewConfigMapReconciler(
				c, deps.log, cfg, deps.reloadService, deps.registry, deps.collectors,
				deps.eventRecorder, deps.webhookClient, deps.alerter, nil, nsCache,
			)
			assertReconcileSuccess(t, reconciler, reconcileRequest("shared-config", "other-namespace"))

			var got []string
			for _, ns := range allNamespaces {
				var d appsv1.Deployment
				if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "app"}, &d); err != nil {
					t.Fatal(err)
				}
				if d.Spec.Template.Annotations[cfg.Annotations.LastReloadedFrom] != "" {
					got = append(got, ns)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("reloaded namespaces = %v, want %v", got, tt.want)
			}
		})
	}
}
