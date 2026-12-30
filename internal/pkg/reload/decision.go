package reload

import (
	"time"

	"github.com/stakater/Reloader/internal/pkg/workload"
)

// ReloadDecision contains the result of evaluating whether to reload a workload.
// External, decision-only consumers should use the public matcher package instead.
type ReloadDecision struct {
	// Workload is the workload accessor.
	Workload workload.Workload
	// ShouldReload indicates whether the workload should be reloaded.
	ShouldReload bool
	// AutoReload indicates if this is an auto-reload.
	AutoReload bool
	// Reason provides a human-readable explanation.
	Reason string
	// Hash is the computed hash of the resource content.
	Hash string
	// Suspended is true when the workload matched but is suspended, so it is not reloaded.
	Suspended bool
	// DeferUntil is when the workload's sync windows let the reload happen. The zero time
	// means it may happen now.
	DeferUntil time.Time
}

// IsDeferred reports whether the workload's sync windows block the reload for now.
func (d ReloadDecision) IsDeferred() bool {
	return !d.DeferUntil.IsZero()
}

// FilterDecisions returns only decisions where ShouldReload is true.
func FilterDecisions(decisions []ReloadDecision) []ReloadDecision {
	var result []ReloadDecision
	for _, d := range decisions {
		if d.ShouldReload {
			result = append(result, d)
		}
	}
	return result
}
