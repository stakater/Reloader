package utils

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2" //nolint:revive,staticcheck
)

// Dependency labels. A spec that needs one of these in the cluster carries the label. A run
// that selects such a spec must have the dependency installed: the spec fails otherwise,
// so coverage that did not run is never reported as green. To run without a dependency,
// exclude its label, for example --label-filter='!openshift'.
const (
	LabelArgo      = "argo"
	LabelCSI       = "csi"
	LabelOpenShift = "openshift"
)

// DependencyLabel returns the label of the cluster dependency a workload type needs, or ""
// for the built-in workload types.
func DependencyLabel(wt WorkloadType) string {
	switch wt {
	case WorkloadArgoRollout:
		return LabelArgo
	case WorkloadDeploymentConfig:
		return LabelOpenShift
	default:
		return ""
	}
}

// MissingDependencyMessage explains a missing dependency and how to fix the run.
func MissingDependencyMessage(label, what string) string {
	install := "install it with `make e2e-setup`"
	if label == LabelOpenShift {
		install = "run on an OpenShift cluster"
	}
	return fmt.Sprintf("%s is not installed in the cluster, but the selected specs need it (label %q). "+
		"Either %s, or exclude these specs with E2E_LABEL_FILTER / --label-filter='!%s'.", what, label, install, label)
}

// FailMissingDependency fails the current spec or suite setup because a dependency is missing.
func FailMissingDependency(label, what string) {
	Fail(MissingDependencyMessage(label, what), 1)
}

// Require returns the adapter for the workload type. If its dependency is not installed, the
// spec fails instead of being skipped.
func (r *AdapterRegistry) Require(wt WorkloadType) WorkloadAdapter {
	adapter := r.adapters[wt]
	if adapter == nil {
		label := DependencyLabel(wt)
		if label == "" {
			Fail(fmt.Sprintf("no adapter registered for %s", wt), 1)
		}
		FailMissingDependency(label, string(wt)+" support")
	}
	return adapter
}
