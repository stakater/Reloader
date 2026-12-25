package workload

import (
	"context"
	"fmt"
	"time"

	argorolloutv1alpha1 "github.com/argoproj/argo-rollouts/pkg/apis/rollouts/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// RolloutStrategy defines how Argo Rollouts are updated.
type RolloutStrategy string

const (
	// RolloutStrategyRollout performs a standard rollout update.
	RolloutStrategyRollout RolloutStrategy = "rollout"

	// RolloutStrategyRestart sets the restartAt field to trigger a restart.
	RolloutStrategyRestart RolloutStrategy = "restart"
)

// rolloutAccessor implements PodTemplateAccessor for Rollout.
type rolloutAccessor struct {
	rollout  *argorolloutv1alpha1.Rollout
	template *corev1.PodTemplateSpec
}

func (a *rolloutAccessor) GetPodTemplateSpec() *corev1.PodTemplateSpec {
	return a.template
}

func (a *rolloutAccessor) GetObjectMeta() *metav1.ObjectMeta {
	return &a.rollout.ObjectMeta
}

// RolloutWorkload wraps an Argo Rollout.
type RolloutWorkload struct {
	*BaseWorkload[*argorolloutv1alpha1.Rollout]
	accessor                   *rolloutAccessor
	refTemplate                *corev1.PodTemplateSpec
	strategyAnnotation         string
	lastReloadedFromAnnotation string
}

// NewRolloutWorkload creates a new RolloutWorkload.
// The refTemplate parameter is the pod template of the Deployment in spec.workloadRef,
// or nil to use the Rollout's own template.
// The strategyAnnotation parameter specifies the annotation key used to determine
// the rollout strategy (from config.Annotations.RolloutStrategy).
// The lastReloadedFromAnnotation parameter specifies the annotation key that records
// the last reload (from config.Annotations.LastReloadedFrom).
func NewRolloutWorkload(
	r *argorolloutv1alpha1.Rollout,
	refTemplate *corev1.PodTemplateSpec,
	strategyAnnotation, lastReloadedFromAnnotation string,
) *RolloutWorkload {
	original := r.DeepCopy()
	accessor := &rolloutAccessor{rollout: r}
	w := &RolloutWorkload{
		BaseWorkload:               NewBaseWorkload(r, original, accessor, KindArgoRollout),
		accessor:                   accessor,
		refTemplate:                refTemplate,
		strategyAnnotation:         strategyAnnotation,
		lastReloadedFromAnnotation: lastReloadedFromAnnotation,
	}
	w.resetTemplate()
	return w
}

// resetTemplate selects the pod template that reload changes are applied to.
// A restart must not change the Rollout's template, because that would start a new
// revision, so it works on a copy that is never written back.
func (w *RolloutWorkload) resetTemplate() {
	template := &w.Object().Spec.Template
	if w.getStrategy() == RolloutStrategyRestart {
		if w.refTemplate != nil {
			template = w.refTemplate
		}
		template = template.DeepCopy()
	}
	w.accessor.template = template

	// A restart records its last reload on the Rollout itself; restore it so that the
	// same change is not applied twice.
	if w.lastReloadedFromAnnotation != "" && w.getStrategy() == RolloutStrategyRestart {
		if last := w.GetAnnotations()[w.lastReloadedFromAnnotation]; last != "" {
			w.SetPodTemplateAnnotation(w.lastReloadedFromAnnotation, last)
		}
	}
}

// ResetOriginal resets the original state and discards template changes from a failed attempt.
func (w *RolloutWorkload) ResetOriginal() {
	w.BaseWorkload.ResetOriginal()
	w.resetTemplate()
}

// listRollouts lists Rollouts, resolving the pod template of those that use spec.workloadRef.
func listRollouts(
	ctx context.Context, c client.Client, namespace, strategyAnnotation, lastReloadedFromAnnotation string,
) ([]Workload, error) {
	var list argorolloutv1alpha1.RolloutList
	if err := c.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	result := make([]Workload, len(list.Items))
	for i := range list.Items {
		rollout := &list.Items[i]
		refTemplate, err := workloadRefTemplate(ctx, c, rollout, strategyAnnotation)
		if err != nil {
			return nil, err
		}
		result[i] = NewRolloutWorkload(rollout, refTemplate, strategyAnnotation, lastReloadedFromAnnotation)
	}
	return result, nil
}

// workloadRefTemplate returns the pod template of the Deployment in spec.workloadRef.
// It returns nil unless the Rollout uses the restart strategy: the default strategy
// changes the pod template, which a Rollout with a workloadRef does not own.
func workloadRefTemplate(
	ctx context.Context, c client.Client, rollout *argorolloutv1alpha1.Rollout, strategyAnnotation string,
) (*corev1.PodTemplateSpec, error) {
	ref := rollout.Spec.WorkloadRef
	if ref == nil || ref.Name == "" || ref.Kind != string(KindDeployment) ||
		(ref.APIVersion != "" && ref.APIVersion != appsv1.SchemeGroupVersion.String()) ||
		ToRolloutStrategy(rollout.Annotations[strategyAnnotation]) != RolloutStrategyRestart {
		return nil, nil
	}

	var deployment appsv1.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: rollout.Namespace, Name: ref.Name}, &deployment); err != nil {
		if errors.IsNotFound(err) {
			logf.FromContext(ctx).V(1).Info("Deployment in workloadRef not found, skipping its pod template",
				"rollout", rollout.Name, "namespace", rollout.Namespace, "deployment", ref.Name)
			return nil, nil
		}
		return nil, fmt.Errorf("getting Deployment %q for Rollout %q: %w", ref.Name, rollout.Name, err)
	}
	return &deployment.Spec.Template, nil
}

// Ensure RolloutWorkload implements Workload.
var _ Workload = (*RolloutWorkload)(nil)

// Update updates the Rollout. It uses the rollout strategy annotation to determine
// whether to do a standard rollout or set the restartAt field.
func (w *RolloutWorkload) Update(ctx context.Context, c client.Client) error {
	if w.getStrategy() == RolloutStrategyRestart {
		rollout := w.Object()
		restartAt := metav1.NewTime(time.Now().UTC())
		rollout.Spec.RestartAt = &restartAt
		if w.lastReloadedFromAnnotation != "" {
			if last := w.GetPodTemplateAnnotations()[w.lastReloadedFromAnnotation]; last != "" {
				metav1.SetMetaDataAnnotation(&rollout.ObjectMeta, w.lastReloadedFromAnnotation, last)
			}
		}
	}
	return c.Patch(ctx, w.Object(), client.MergeFrom(w.Original()), client.FieldOwner(FieldManager))
}

// getStrategy returns the rollout strategy from the annotation.
func (w *RolloutWorkload) getStrategy() RolloutStrategy {
	annotations := w.Object().GetAnnotations()
	if annotations == nil {
		return RolloutStrategyRollout
	}
	strategy := annotations[w.strategyAnnotation]
	switch RolloutStrategy(strategy) {
	case RolloutStrategyRestart:
		return RolloutStrategyRestart
	default:
		return RolloutStrategyRollout
	}
}

func (w *RolloutWorkload) DeepCopy() Workload {
	return NewRolloutWorkload(w.Object().DeepCopy(), w.refTemplate.DeepCopy(), w.strategyAnnotation, w.lastReloadedFromAnnotation)
}

// GetRollout returns the underlying Rollout for special handling.
func (w *RolloutWorkload) GetRollout() *argorolloutv1alpha1.Rollout {
	return w.Object()
}

// GetStrategy returns the configured rollout strategy.
func (w *RolloutWorkload) GetStrategy() RolloutStrategy {
	return w.getStrategy()
}

// String returns a string representation of the strategy.
func (s RolloutStrategy) String() string {
	return string(s)
}

// ToRolloutStrategy converts a string to RolloutStrategy.
func ToRolloutStrategy(s string) RolloutStrategy {
	switch RolloutStrategy(s) {
	case RolloutStrategyRestart:
		return RolloutStrategyRestart
	case RolloutStrategyRollout:
		return RolloutStrategyRollout
	default:
		return RolloutStrategyRollout
	}
}

// Validate checks if the rollout strategy is valid.
func (s RolloutStrategy) Validate() error {
	switch s {
	case RolloutStrategyRollout, RolloutStrategyRestart:
		return nil
	default:
		return fmt.Errorf("invalid rollout strategy: %s", s)
	}
}
