package reload

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"

	"github.com/stakater/Reloader/internal/pkg/workload"
	"github.com/stakater/Reloader/pkg/config"
	"github.com/stakater/Reloader/pkg/matcher"
)

// Service orchestrates the reload logic for ConfigMaps and Secrets.
// External, decision-only consumers should use the public matcher package instead.
type Service struct {
	cfg      *config.Config
	log      logr.Logger
	hasher   *Hasher
	matcher  *matcher.Matcher
	strategy Strategy
	// reportedAnnotationErrors remembers annotation problems already logged. The
	// annotations are static while this runs once per workload per event, so without
	// it one typo on a templated workload floods the log for the process lifetime.
	reportedAnnotationErrors sync.Map
}

// NewService creates a new reload Service with the given configuration.
func NewService(cfg *config.Config, log logr.Logger) *Service {
	return &Service{
		cfg:      cfg,
		log:      log,
		hasher:   NewHasher(),
		matcher:  matcher.NewMatcher(cfg),
		strategy: NewStrategy(cfg),
	}
}

// Process evaluates all workloads to determine which should be reloaded.
func (s *Service) Process(change ResourceChange, workloads []workload.Workload) []ReloadDecision {
	if change.IsNil() {
		return nil
	}

	if !s.shouldProcessEvent(change.GetEventType()) {
		return nil
	}

	hash := change.ComputeHash(s.hasher)
	if change.GetEventType() == EventTypeDelete {
		hash = s.hasher.EmptyHash()
	}

	return s.processResource(
		change.GetName(),
		change.GetNamespace(),
		change.GetAnnotations(),
		change.GetResourceType(),
		hash,
		workloads,
	)
}

func (s *Service) processResource(
	resourceName string,
	resourceNamespace string,
	resourceAnnotations map[string]string,
	resourceType matcher.ResourceType,
	hash string,
	workloads []workload.Workload,
) []ReloadDecision {
	var decisions []ReloadDecision

	for _, wl := range workloads {
		if wl.GetNamespace() != resourceNamespace {
			continue
		}

		if s.cfg.IsWorkloadIgnored(string(wl.Kind())) {
			continue
		}

		var usesResource bool
		switch resourceType {
		case matcher.ResourceTypeConfigMap:
			usesResource = wl.UsesConfigMap(resourceName)
		case matcher.ResourceTypeSecret:
			usesResource = wl.UsesSecret(resourceName)
		case matcher.ResourceTypeSecretProviderClass:
			// Annotation-only matching (parity with master): the workload's
			// annotations alone decide the reload; no volume-uses scan.
			usesResource = true
		}

		input := matcher.MatchInput{
			ResourceName:        resourceName,
			ResourceNamespace:   resourceNamespace,
			ResourceType:        resourceType,
			ResourceAnnotations: resourceAnnotations,
			WorkloadAnnotations: wl.GetAnnotations(),
			PodAnnotations:      wl.GetPodTemplateAnnotations(),
		}

		matchResult := s.matcher.ShouldReload(input)
		// Without annotations of its own, a Rollout honors an opt-out on its Deployment.
		if ref := wl.ReferencedDeployment(); ref != nil && matchResult.AutoReloadAll {
			input.WorkloadAnnotations = ref.GetAnnotations()
			matchResult = s.matcher.ShouldReload(input)
		}

		for _, err := range matchResult.Errors {
			s.reportAnnotationError(err, wl, resourceNamespace)
		}

		shouldReload := matchResult.ShouldReload
		if matchResult.AutoReload && !usesResource {
			shouldReload = false
		}

		// A suspended workload is decided here, before it is counted as matched, logged as
		// reloading or sent to a webhook (#822).
		suspended := shouldReload && wl.IsSuspended()
		reason := matchResult.Reason
		if suspended {
			shouldReload = false
			reason = "workload is suspended"
			s.log.Info("skipping reload of suspended workload",
				"kind", wl.Kind(), "workload", wl.GetName(), "namespace", wl.GetNamespace())
		}

		decisions = append(
			decisions, ReloadDecision{
				Workload:     wl,
				ShouldReload: shouldReload,
				AutoReload:   matchResult.AutoReload,
				Reason:       reason,
				Hash:         hash,
				Suspended:    suspended,
			},
		)
	}

	s.skipReferencedDeployments(decisions)
	return decisions
}

// skipReferencedDeployments drops the reload of a Deployment when a Rollout that references
// it is reloaded for the same change. Changing the Deployment as well would start a second
// reload, and a full rollout even when the Rollout asks for a restart.
func (s *Service) skipReferencedDeployments(decisions []ReloadDecision) {
	for _, rollout := range decisions {
		ref := rollout.Workload.ReferencedDeployment()
		if ref == nil || !rollout.ShouldReload {
			continue
		}
		for i := range decisions {
			d := &decisions[i]
			if d.ShouldReload && d.Workload.Kind() == workload.KindDeployment && d.Workload.GetName() == ref.GetName() {
				d.ShouldReload = false
				d.Reason = "reloaded through its Rollout"
				s.log.Info("skipping reload of Deployment, its Rollout is reloaded instead",
					"workload", d.Workload.GetName(), "rollout", rollout.Workload.GetName(), "namespace", d.Workload.GetNamespace())
			}
		}
	}
}

func (s *Service) shouldProcessEvent(eventType EventType) bool {
	switch eventType {
	case EventTypeCreate:
		return s.cfg.ReloadOnCreate
	case EventTypeDelete:
		return s.cfg.ReloadOnDelete
	case EventTypeUpdate:
		return true
	default:
		return false
	}
}

// ApplyReload applies the reload strategy to a workload.
func (s *Service) ApplyReload(
	ctx context.Context,
	wl workload.Workload,
	resourceName string,
	resourceType matcher.ResourceType,
	namespace string,
	hash string,
	autoReload bool,
) (bool, error) {
	container := s.findTargetContainer(wl, resourceName, resourceType, autoReload)

	input := StrategyInput{
		ResourceName:   resourceName,
		ResourceType:   resourceType,
		Namespace:      namespace,
		Hash:           hash,
		Container:      container,
		PodAnnotations: wl.GetPodTemplateAnnotations(),
		AutoReload:     autoReload,
	}

	strategy := s.strategy
	// Pod template changes are not saved here, so track reloads via last-reloaded-from.
	if wl.RestartsInPlace() {
		strategy = NewAnnotationStrategy(s.cfg)
	}

	updated, err := strategy.Apply(input)
	if err != nil {
		return false, err
	}

	if updated {
		// Attribution annotation is informational; log errors but don't fail reloads
		if err := s.setAttributionAnnotation(wl, resourceName, resourceType, namespace, hash, container); err != nil {
			s.log.V(1).Info("failed to set attribution annotation", "error", err, "workload", wl.GetName())
		}
	}

	return updated, nil
}

func (s *Service) setAttributionAnnotation(
	wl workload.Workload,
	resourceName string,
	resourceType matcher.ResourceType,
	namespace string,
	hash string,
	container *corev1.Container,
) error {
	containerName := ""
	if container != nil {
		containerName = container.Name
	}

	source := ReloadSource{
		Kind:       string(resourceType),
		Name:       resourceName,
		Namespace:  namespace,
		Hash:       hash,
		Containers: []string{containerName},
		ReloadedAt: time.Now().UTC(),
	}

	sourceJSON, err := json.Marshal(source)
	if err != nil {
		return fmt.Errorf("failed to marshal reload source: %w", err)
	}

	wl.SetPodTemplateAnnotation(s.cfg.Annotations.LastReloadedFrom, string(sourceJSON))
	return nil
}

func (s *Service) findTargetContainer(
	wl workload.Workload,
	resourceName string,
	resourceType matcher.ResourceType,
	autoReload bool,
) *corev1.Container {
	containers := wl.GetContainers()
	if len(containers) == 0 {
		return nil
	}

	if !autoReload {
		return &containers[0]
	}

	volumes := wl.GetVolumes()
	initContainers := wl.GetInitContainers()

	volumeName := s.findVolumeUsingResource(volumes, resourceName, resourceType)
	if volumeName != "" {
		container := s.findContainerWithVolumeMount(containers, volumeName)
		if container != nil {
			return container
		}
		container = s.findContainerWithVolumeMount(initContainers, volumeName)
		if container != nil {
			return &containers[0]
		}
	}

	container := s.findContainerWithEnvRef(containers, resourceName, resourceType)
	if container != nil {
		return container
	}

	container = s.findContainerWithEnvRef(initContainers, resourceName, resourceType)
	if container != nil {
		return &containers[0]
	}

	return &containers[0]
}

func (s *Service) findVolumeUsingResource(volumes []corev1.Volume, resourceName string, resourceType matcher.ResourceType) string {
	for _, vol := range volumes {
		switch resourceType {
		case matcher.ResourceTypeConfigMap:
			if vol.ConfigMap != nil && vol.ConfigMap.Name == resourceName {
				return vol.Name
			}
			if vol.Projected != nil {
				for _, src := range vol.Projected.Sources {
					if src.ConfigMap != nil && src.ConfigMap.Name == resourceName {
						return vol.Name
					}
				}
			}
		case matcher.ResourceTypeSecret:
			if vol.Secret != nil && vol.Secret.SecretName == resourceName {
				return vol.Name
			}
			if vol.Projected != nil {
				for _, src := range vol.Projected.Sources {
					if src.Secret != nil && src.Secret.Name == resourceName {
						return vol.Name
					}
				}
			}
		case matcher.ResourceTypeSecretProviderClass:
			// Match the CSI volume that references this SPC.
			if vol.CSI != nil && vol.CSI.VolumeAttributes["secretProviderClass"] == resourceName {
				return vol.Name
			}
		}
	}
	return ""
}

func (s *Service) findContainerWithVolumeMount(containers []corev1.Container, volumeName string) *corev1.Container {
	for i := range containers {
		for _, mount := range containers[i].VolumeMounts {
			if mount.Name == volumeName {
				return &containers[i]
			}
		}
	}
	return nil
}

func (s *Service) findContainerWithEnvRef(containers []corev1.Container, resourceName string, resourceType matcher.ResourceType) *corev1.Container {
	for i := range containers {
		for _, env := range containers[i].Env {
			if env.ValueFrom == nil {
				continue
			}
			switch resourceType {
			case matcher.ResourceTypeConfigMap:
				if env.ValueFrom.ConfigMapKeyRef != nil && env.ValueFrom.ConfigMapKeyRef.Name == resourceName {
					return &containers[i]
				}
			case matcher.ResourceTypeSecret:
				if env.ValueFrom.SecretKeyRef != nil && env.ValueFrom.SecretKeyRef.Name == resourceName {
					return &containers[i]
				}
			}
		}

		for _, envFrom := range containers[i].EnvFrom {
			switch resourceType {
			case matcher.ResourceTypeConfigMap:
				if envFrom.ConfigMapRef != nil && envFrom.ConfigMapRef.Name == resourceName {
					return &containers[i]
				}
			case matcher.ResourceTypeSecret:
				if envFrom.SecretRef != nil && envFrom.SecretRef.Name == resourceName {
					return &containers[i]
				}
			}
		}
	}
	return nil
}

// Hasher returns the hasher used by this service.
func (s *Service) Hasher() *Hasher {
	return s.hasher
}

// reportAnnotationError logs an annotation problem the first time it is seen. Keying
// on the error text, which names the offending annotation and pattern, collapses the
// same typo templated across many workloads into one line.
func (s *Service) reportAnnotationError(err error, wl workload.Workload, namespace string) {
	if _, seen := s.reportedAnnotationErrors.LoadOrStore(err.Error(), struct{}{}); seen {
		return
	}
	s.log.Error(
		err, "problem evaluating reload annotations",
		"workload", wl.GetName(), "kind", wl.Kind(), "namespace", namespace,
	)
}
