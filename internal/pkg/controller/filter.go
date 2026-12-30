package controller

import (
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/stakater/Reloader/internal/pkg/reload"
	"github.com/stakater/Reloader/pkg/config"
)

// BuildEventFilter combines a resource-specific predicate with common filters.
func BuildEventFilter(resourcePredicate predicate.Predicate, cfg *config.Config) predicate.Predicate {
	return predicate.And(
		resourcePredicate,
		reload.NamespaceFilterPredicate(cfg),
		reload.LabelSelectorPredicate(cfg),
		reload.IgnoreAnnotationPredicate(cfg),
		createEventPredicate(cfg),
	)
}

func createEventPredicate(cfg *config.Config) predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			if !cfg.ReloadOnCreate {
				return false
			}
			// SyncAfterRestart processes every create, including the
			// initial-sync replay of resources that already existed.
			if cfg.SyncAfterRestart {
				return true
			}
			// Otherwise skip the initial list, which the informer delivers as
			// create events for resources that already existed. With leader
			// election it arrives when this replica becomes the leader, which
			// can be long after the process started.
			return !e.IsInInitialList
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return true
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return cfg.ReloadOnDelete
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return false
		},
	}
}
