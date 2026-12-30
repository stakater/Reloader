package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/stakater/Reloader/internal/pkg/alerting"
	"github.com/stakater/Reloader/internal/pkg/events"
	"github.com/stakater/Reloader/internal/pkg/metrics"
	"github.com/stakater/Reloader/internal/pkg/reload"
	"github.com/stakater/Reloader/internal/pkg/webhook"
	"github.com/stakater/Reloader/internal/pkg/workload"
	"github.com/stakater/Reloader/pkg/matcher"
)

// ReloadHandler handles the common reload workflow.
type ReloadHandler struct {
	Client        client.Client
	Lister        *workload.Lister
	ReloadService *reload.Service
	WebhookClient *webhook.Client
	Collectors    *metrics.Collectors
	EventRecorder *events.Recorder
	Alerter       alerting.Alerter
	PauseHandler  *reload.PauseHandler

	// failed holds, per reconcile request, the workloads that could not be updated and are
	// waiting for a retry. It needs no lock: a controller runs one reconcile at a time.
	failed map[types.NamespacedName]failedReloads
}

// failedReloads lists the workloads that were not updated for one version of a resource.
type failedReloads struct {
	hash      string
	workloads map[workloadKey]struct{}
}

type workloadKey struct {
	kind workload.Kind
	name string
}

// Process handles the reload workflow: list workloads, get decisions, webhook or apply.
func (h *ReloadHandler) Process(
	ctx context.Context,
	request types.NamespacedName,
	namespace, resourceName string,
	resourceType matcher.ResourceType,
	getDecisions func([]workload.Workload) []reload.ReloadDecision,
	log logr.Logger,
) (ctrl.Result, error) {
	workloads, err := h.Lister.List(ctx, namespace)
	if err != nil {
		log.Error(err, "failed to list workloads")
		h.Collectors.RecordError("list_workloads")
		return ctrl.Result{}, err
	}

	workloadsByKind := make(map[string]int)
	for _, w := range workloads {
		workloadsByKind[string(w.Kind())]++
	}
	for kind, count := range workloadsByKind {
		h.Collectors.RecordWorkloadsScanned(kind, count)
	}

	all := getDecisions(workloads)
	suspended := slices.ContainsFunc(all, func(d reload.ReloadDecision) bool { return d.Suspended })
	decisions := h.onlyFailed(request, reload.FilterDecisions(all))

	matchedByKind := make(map[string]int)
	for _, d := range decisions {
		matchedByKind[string(d.Workload.Kind())]++
	}
	for kind, count := range matchedByKind {
		h.Collectors.RecordWorkloadsMatched(kind, count)
	}

	// Like the other skipped_total reasons, this counts the event, with one reason at most. Each
	// suspended workload is still named in the "skipping reload of suspended workload" log line.
	switch {
	case len(decisions) == 0 && suspended:
		h.Collectors.RecordSkipped("suspended")
	case len(decisions) == 0:
		h.Collectors.RecordSkipped("no_match")
	}

	if h.WebhookClient.IsConfigured() && len(decisions) > 0 {
		return h.sendWebhook(ctx, resourceName, namespace, resourceType, decisions, log)
	}

	return ctrl.Result{}, h.applyReloads(ctx, request, resourceName, namespace, resourceType, decisions, log)
}

// onlyFailed narrows the decisions to the workloads that still need this version of the resource
// when an earlier attempt updated only some of them. The others must not be reloaded again: a
// CronJob would start another Job, and a cached Deployment may not show its reload yet.
func (h *ReloadHandler) onlyFailed(request types.NamespacedName, decisions []reload.ReloadDecision) []reload.ReloadDecision {
	failed, ok := h.failed[request]
	if !ok {
		return decisions
	}
	return slices.DeleteFunc(decisions, func(d reload.ReloadDecision) bool {
		_, retry := failed.workloads[workloadKey{d.Workload.Kind(), d.Workload.GetName()}]
		return d.Hash == failed.hash && !retry
	})
}

// forget drops the workloads waiting for a retry of the request.
func (h *ReloadHandler) forget(request types.NamespacedName) {
	delete(h.failed, request)
}

func (h *ReloadHandler) sendWebhook(
	ctx context.Context,
	resourceName, namespace string,
	resourceType matcher.ResourceType,
	decisions []reload.ReloadDecision,
	log logr.Logger,
) (ctrl.Result, error) {
	var workloads []webhook.WorkloadInfo
	var hash string
	for _, d := range decisions {
		workloads = append(
			workloads, webhook.WorkloadInfo{
				Kind:      string(d.Workload.Kind()),
				Name:      d.Workload.GetName(),
				Namespace: d.Workload.GetNamespace(),
			},
		)
		if hash == "" {
			hash = d.Hash
		}
	}

	payload := webhook.Payload{
		Kind:         string(resourceType),
		Namespace:    namespace,
		ResourceName: resourceName,
		ResourceType: string(resourceType),
		Hash:         hash,
		Timestamp:    time.Now().UTC(),
		Workloads:    workloads,
	}

	actionStartTime := time.Now()
	if err := h.WebhookClient.Send(ctx, payload); err != nil {
		log.Error(err, "failed to send webhook notification")
		h.Collectors.RecordReload(false, namespace)
		h.Collectors.RecordAction("webhook", "error", time.Since(actionStartTime))
		h.Collectors.RecordError("webhook_send")
		return ctrl.Result{}, err
	}

	log.Info(
		"webhook notification sent",
		"resource", resourceName,
		"workloadCount", len(workloads),
	)
	h.Collectors.RecordReload(true, namespace)
	h.Collectors.RecordAction("webhook", "success", time.Since(actionStartTime))
	return ctrl.Result{}, nil
}

// applyReloads updates every workload and returns the errors worth a retry.
func (h *ReloadHandler) applyReloads(
	ctx context.Context,
	request types.NamespacedName,
	resourceName, resourceNamespace string,
	resourceType matcher.ResourceType,
	decisions []reload.ReloadDecision,
	log logr.Logger,
) error {
	h.forget(request)
	var errs []error

	// Carry this reconcile's logger, and the resource context it already holds, into
	// the update helpers rather than letting them pick up the manager's own logger.
	ctx = logf.IntoContext(ctx, log)

	for _, decision := range decisions {
		log.Info(
			"reloading workload",
			"workload", decision.Workload.GetName(),
			"kind", decision.Workload.Kind(),
			"reason", decision.Reason,
		)

		actionStartTime := time.Now()
		updated, err := UpdateWorkloadWithRetry(
			ctx,
			h.Client,
			h.ReloadService,
			h.PauseHandler,
			decision.Workload,
			resourceName,
			resourceType,
			resourceNamespace,
			decision.Hash,
			decision.AutoReload,
		)
		actionLatency := time.Since(actionStartTime)

		if err != nil {
			log.Error(
				err, "failed to update workload",
				"workload", decision.Workload.GetName(),
				"kind", decision.Workload.Kind(),
			)
			h.EventRecorder.ReloadFailed(decision.Workload.GetObject(), resourceType.Kind(), resourceName, err)
			h.Collectors.RecordReload(false, resourceNamespace)
			h.Collectors.RecordAction(string(decision.Workload.Kind()), "error", actionLatency)
			h.Collectors.RecordError("update_workload")
			if !errors.Is(err, reconcile.TerminalError(nil)) {
				h.addFailed(request, decision)
				errs = append(errs, fmt.Errorf("%s %s: %w", decision.Workload.Kind(), decision.Workload.GetName(), err))
			}
			continue
		}

		if updated {
			h.EventRecorder.ReloadSuccess(decision.Workload.GetObject(), resourceType.Kind(), resourceName)
			h.Collectors.RecordReload(true, resourceNamespace)
			h.Collectors.RecordAction(string(decision.Workload.Kind()), "success", actionLatency)
			log.Info(
				"workload reloaded successfully",
				"workload", decision.Workload.GetName(),
				"kind", decision.Workload.Kind(),
			)

			if err := h.Alerter.Send(
				ctx, alerting.AlertMessage{
					WorkloadKind:      string(decision.Workload.Kind()),
					WorkloadName:      decision.Workload.GetName(),
					WorkloadNamespace: decision.Workload.GetNamespace(),
					ResourceKind:      resourceType.Kind(),
					ResourceName:      resourceName,
					ResourceNamespace: resourceNamespace,
					Timestamp:         time.Now().UTC(),
				},
			); err != nil {
				log.Error(err, "failed to send alert")
			}
		} else {
			h.Collectors.RecordAction(string(decision.Workload.Kind()), "no_change", actionLatency)
		}
	}

	return errors.Join(errs...)
}

func (h *ReloadHandler) addFailed(request types.NamespacedName, decision reload.ReloadDecision) {
	if h.failed == nil {
		h.failed = make(map[types.NamespacedName]failedReloads)
	}
	failed, ok := h.failed[request]
	if !ok {
		failed = failedReloads{hash: decision.Hash, workloads: make(map[workloadKey]struct{})}
		h.failed[request] = failed
	}
	failed.workloads[workloadKey{decision.Workload.Kind(), decision.Workload.GetName()}] = struct{}{}
}
