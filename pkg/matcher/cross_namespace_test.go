package matcher

import (
	"testing"

	"github.com/stakater/Reloader/pkg/config"
)

func TestMatcher_CrossNamespace(t *testing.T) {
	const (
		reload  = "configmap.reloader.stakater.com/reload"
		exclude = "configmaps.exclude.reloader.stakater.com/reload"
		auto    = "reloader.stakater.com/auto"
		search  = "reloader.stakater.com/search"
		match   = "reloader.stakater.com/match"
	)

	// The changed ConfigMap is always other-namespace/shared-config.
	tests := []struct {
		name          string
		allowed       string // opt-in value; "" means "test", "-" means no annotation
		autoReloadAll bool
		workloadNS    string
		annotations   map[string]string
		want          bool
	}{
		{name: "qualified reference", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}, want: true},
		{name: "allowed list", allowed: "third-namespace, test", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}, want: true},
		{name: "all namespaces allowed", allowed: "*", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}, want: true},
		{name: "not opted in", allowed: "-", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}},
		{name: "allowed names are not prefixes", allowed: "test-2,tes", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}},
		{name: "own namespace needs no opt-in", allowed: "-", workloadNS: "other-namespace", annotations: map[string]string{reload: "other-namespace/shared-config"}, want: true},
		{name: "a different namespace allowed", allowed: "third-namespace", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-config"}},
		{name: "mixed list", workloadNS: "test", annotations: map[string]string{reload: "local-config, other-namespace/shared-config"}, want: true},
		{name: "regex in the name part", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/shared-.*"}, want: true},
		{name: "regex in the namespace part is not supported", workloadNS: "test", annotations: map[string]string{reload: "other-.*/shared-config"}},
		{name: "reference to a third namespace", workloadNS: "test", annotations: map[string]string{reload: "third-namespace/shared-config"}},
		{name: "bare name does not cross", workloadNS: "test", annotations: map[string]string{reload: "shared-config"}},
		{name: "bare catch-all regex does not cross", workloadNS: "test", annotations: map[string]string{reload: ".*"}},
		{name: "auto does not cross", workloadNS: "test", annotations: map[string]string{auto: "true"}},
		{name: "search does not cross", workloadNS: "test", annotations: map[string]string{search: "true"}},
		{name: "auto-reload-all does not cross", autoReloadAll: true, workloadNS: "test"},
		{name: "bare name in the same namespace", workloadNS: "other-namespace", annotations: map[string]string{reload: "shared-config"}, want: true},
		{name: "qualified own namespace", workloadNS: "other-namespace", annotations: map[string]string{reload: "other-namespace/shared-config"}, want: true},
		{name: "other namespace, same name, from the resource's namespace", workloadNS: "other-namespace", annotations: map[string]string{reload: "third-namespace/shared-config"}},
		{name: "regex containing a slash keeps working", workloadNS: "other-namespace", annotations: map[string]string{reload: "[^/]+-config"}, want: true},
		{name: "unset workload namespace means the same namespace", annotations: map[string]string{reload: "shared-config"}, want: true},
		{name: "bare exclude only covers the workload's namespace", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/.*", exclude: "shared-config"}, want: true},
		{name: "qualified exclude", workloadNS: "test", annotations: map[string]string{reload: "other-namespace/.*", exclude: "other-namespace/shared-config"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.NewDefault()
			cfg.AutoReloadAll = tt.autoReloadAll
			resourceAnnotations := map[string]string{match: "true"}
			switch tt.allowed {
			case "":
				resourceAnnotations[cfg.Annotations.AllowedNamespaces] = "test"
			case "-": // no opt-in annotation
			default:
				resourceAnnotations[cfg.Annotations.AllowedNamespaces] = tt.allowed
			}
			got := NewMatcher(cfg).ShouldReload(MatchInput{
				ResourceName:        "shared-config",
				ResourceNamespace:   "other-namespace",
				ResourceType:        ResourceTypeConfigMap,
				ResourceAnnotations: resourceAnnotations,
				WorkloadNamespace:   tt.workloadNS,
				WorkloadAnnotations: tt.annotations,
			})
			if got.ShouldReload != tt.want {
				t.Errorf("ShouldReload = %v (%s), want %v", got.ShouldReload, got.Reason, tt.want)
			}
		})
	}
}

func TestMatcher_CrossNamespace_SecretProviderClassUnsupported(t *testing.T) {
	cfg := config.NewDefault()
	got := NewMatcher(cfg).ShouldReload(MatchInput{
		ResourceName:        "spc",
		ResourceNamespace:   "other",
		ResourceType:        ResourceTypeSecretProviderClass,
		ResourceAnnotations: map[string]string{cfg.Annotations.AllowedNamespaces: "*"},
		WorkloadNamespace:   "test",
		WorkloadAnnotations: map[string]string{cfg.Annotations.SecretProviderClassReload: "other/spc"},
	})
	if got.ShouldReload {
		t.Error("SecretProviderClass references should not cross namespaces")
	}
}
