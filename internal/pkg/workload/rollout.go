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
	refDeployment              *DeploymentWorkload
	strategyAnnotation         string
	lastReloadedFromAnnotation string
}

// NewRolloutWorkload creates a new RolloutWorkload.
// The refDeployment parameter is the Deployment in spec.workloadRef, or nil to use the
// Rollout's own pod template.
// The strategyAnnotation parameter specifies the annotation key used to determine
// the rollout strategy (from config.Annotations.RolloutStrategy).
// The lastReloadedFromAnnotation parameter specifies the annotation key that records
// the last reload (from config.Annotations.LastReloadedFrom).
func NewRolloutWorkload(
	r *argorolloutv1alpha1.Rollout,
	refDeployment *appsv1.Deployment,
	strategyAnnotation, lastReloadedFromAnnotation string,
) *RolloutWorkload {
	original := r.DeepCopy()
	accessor := &rolloutAccessor{rollout: r}
	w := &RolloutWorkload{
		BaseWorkload:               NewBaseWorkload(r, original, accessor, KindArgoRollout),
		accessor:                   accessor,
		strategyAnnotation:         strategyAnnotation,
		lastReloadedFromAnnotation: lastReloadedFromAnnotation,
	}
	if refDeployment != nil {
		w.refDeployment = NewDeploymentWorkload(refDeployment)
	}
	w.resetTemplate()
	return w
}

// resetTemplate selects the pod template that reload changes are applied to: the
// referenced Deployment's, or the Rollout's own. A restart must not change either,
// because that would start a new revision, so it works on a copy that is never written back.
func (w *RolloutWorkload) resetTemplate() {
	w.accessor.template = &w.Object().Spec.Template
	if w.refDeployment != nil {
		w.accessor.template = &w.refDeployment.Object().Spec.Template
	}
	if !w.RestartsInPlace() {
		return
	}
	w.accessor.template = w.accessor.template.DeepCopy()
	// A restart records its last reload on the Rollout itself; restore it so that the
	// same change is not applied twice.
	if last, ok := w.GetAnnotations()[w.lastReloadedFromAnnotation]; ok {
		w.SetPodTemplateAnnotation(w.lastReloadedFromAnnotation, last)
	}
}

// ResetOriginal resets the original state and discards template changes from a failed attempt.
func (w *RolloutWorkload) ResetOriginal() {
	w.BaseWorkload.ResetOriginal()
	if w.refDeployment != nil {
		w.refDeployment = NewDeploymentWorkload(w.refDeployment.Original())
	}
	w.resetTemplate()
}

// ReferencedDeployment returns the Deployment in spec.workloadRef, or nil if the Rollout has
// its own pod template.
func (w *RolloutWorkload) ReferencedDeployment() *DeploymentWorkload {
	return w.refDeployment
}

// RestartsInPlace reports whether the Rollout uses the restart strategy.
func (w *RolloutWorkload) RestartsInPlace() bool {
	return w.getStrategy() == RolloutStrategyRestart
}

// listRollouts lists Rollouts, resolving the Deployment of those that use spec.workloadRef.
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
		refDeployment, err := workloadRefDeployment(ctx, c, rollout)
		if err != nil {
			return nil, err
		}
		result[i] = NewRolloutWorkload(rollout, refDeployment, strategyAnnotation, lastReloadedFromAnnotation)
	}
	return result, nil
}

// workloadRefDeployment returns the Deployment in spec.workloadRef, or nil if the Rollout
// does not reference one.
func workloadRefDeployment(
	ctx context.Context, c client.Client, rollout *argorolloutv1alpha1.Rollout,
) (*appsv1.Deployment, error) {
	ref := rollout.Spec.WorkloadRef
	if ref == nil || ref.Name == "" || ref.Kind != string(KindDeployment) ||
		(ref.APIVersion != "" && ref.APIVersion != appsv1.SchemeGroupVersion.String()) {
		return nil, nil
	}

	var deployment appsv1.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: rollout.Namespace, Name: ref.Name}, &deployment); err != nil {
		if errors.IsNotFound(err) {
			logf.FromContext(ctx).V(1).Info("Deployment in workloadRef not found",
				"rollout", rollout.Name, "namespace", rollout.Namespace, "deployment", ref.Name)
			return nil, nil
		}
		return nil, fmt.Errorf("getting Deployment %q for Rollout %q: %w", ref.Name, rollout.Name, err)
	}
	return &deployment, nil
}

// Ensure RolloutWorkload implements Workload.
var _ Workload = (*RolloutWorkload)(nil)

// Update updates the Rollout. It uses the rollout strategy annotation to determine
// whether to do a standard rollout or set the restartAt field. A standard rollout of a
// Rollout with a workloadRef updates the Deployment, which owns the pod template.
func (w *RolloutWorkload) Update(ctx context.Context, c client.Client) error {
	switch {
	case w.RestartsInPlace():
		// Set restartAt field to trigger a restart
		restartAt := metav1.NewTime(time.Now())
		w.Object().Spec.RestartAt = &restartAt
		metav1.SetMetaDataAnnotation(&w.Object().ObjectMeta, w.lastReloadedFromAnnotation,
			w.GetPodTemplateAnnotations()[w.lastReloadedFromAnnotation])
	case w.refDeployment != nil:
		return w.refDeployment.Update(ctx, c)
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
	var refDeployment *appsv1.Deployment
	if w.refDeployment != nil {
		refDeployment = w.refDeployment.Object().DeepCopy()
	}
	return NewRolloutWorkload(w.Object().DeepCopy(), refDeployment, w.strategyAnnotation, w.lastReloadedFromAnnotation)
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
