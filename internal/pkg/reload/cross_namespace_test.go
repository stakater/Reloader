package reload

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/stakater/Reloader/pkg/config"
	"github.com/stakater/Reloader/pkg/matcher"
)

// Same-named resources with identical content in two namespaces are separate changes.
func TestStrategies_CrossNamespaceSameNameAndContent(t *testing.T) {
	cfg := config.NewDefault()
	for _, strategy := range []Strategy{NewEnvVarStrategy(), NewAnnotationStrategy(cfg)} {
		t.Run(strategy.Name(), func(t *testing.T) {
			input := StrategyInput{
				ResourceName:      "shared",
				ResourceType:      matcher.ResourceTypeConfigMap,
				WorkloadNamespace: "local",
				Hash:              "same-hash",
				Container:         &corev1.Container{Name: "app"},
				PodAnnotations:    map[string]string{},
			}
			for _, namespace := range []string{"local", "other-namespace"} {
				input.Namespace = namespace
				for _, want := range []bool{true, false} {
					got, err := strategy.Apply(input)
					if err != nil {
						t.Fatal(err)
					}
					if got != want {
						t.Errorf("Apply() for %s/shared = %v, want %v", namespace, got, want)
					}
				}
			}
		})
	}
}

func TestEnvVarStrategy_CrossNamespaceNames(t *testing.T) {
	container := &corev1.Container{Name: "app"}
	apply := func(namespace, name, hash string) {
		t.Helper()
		if _, err := NewEnvVarStrategy().Apply(StrategyInput{
			ResourceName:      name,
			ResourceType:      matcher.ResourceTypeConfigMap,
			Namespace:         namespace,
			WorkloadNamespace: "local",
			Hash:              hash,
			Container:         container,
		}); err != nil {
			t.Fatal(err)
		}
	}
	names := func() []string {
		var out []string
		for _, env := range container.Env {
			out = append(out, env.Name)
		}
		return out
	}

	apply("local", "other-namespace-config", "h")
	apply("other-namespace", "config", "h")
	apply("other", "namespace-config", "h")
	want := []string{
		"STAKATER_OTHER_NAMESPACE_CONFIG_CONFIGMAP",
		"STAKATER_OTHER_NAMESPACE__CONFIG_CONFIGMAP",
		"STAKATER_OTHER__NAMESPACE_CONFIG_CONFIGMAP",
	}
	if !slices.Equal(names(), want) {
		t.Fatalf("env vars = %v, want %v", names(), want)
	}

	// Deleting the cross-namespace resource removes only its own variable.
	apply("other-namespace", "config", "")
	if want := []string{want[0], want[2]}; !slices.Equal(names(), want) {
		t.Errorf("env vars after delete = %v, want %v", names(), want)
	}
}
