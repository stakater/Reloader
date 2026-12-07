package utils

import (
	"strings"
	"testing"
)

func TestDependencyLabel(t *testing.T) {
	tests := []struct {
		workload WorkloadType
		label    string
	}{
		{WorkloadArgoRollout, "argo"},
		{WorkloadDeploymentConfig, "openshift"},
		{WorkloadDeployment, ""},
		{WorkloadDaemonSet, ""},
		{WorkloadStatefulSet, ""},
		{WorkloadCronJob, ""},
		{WorkloadJob, ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.workload), func(t *testing.T) {
			if got := DependencyLabel(tt.workload); got != tt.label {
				t.Errorf("DependencyLabel(%s) = %q, want %q", tt.workload, got, tt.label)
			}
		})
	}
}

// The failure must tell the reader how to fix it: install the dependency, or exclude the label.
func TestMissingDependencyMessage(t *testing.T) {
	tests := []struct {
		label, what string
		want        []string
		notWant     string
	}{
		{label: LabelArgo, what: "Argo Rollouts", want: []string{"Argo Rollouts", "make e2e-setup", "--label-filter", "!argo"}},
		{label: LabelCSI, what: "The Vault CSI provider", want: []string{"make e2e-setup", "!csi"}},
		// make e2e-setup cannot install OpenShift.
		{label: LabelOpenShift, what: "DeploymentConfig support", want: []string{"OpenShift cluster", "!openshift"}, notWant: "make e2e-setup"},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			msg := MissingDependencyMessage(tt.label, tt.what)
			for _, want := range tt.want {
				if !strings.Contains(msg, want) {
					t.Errorf("message %q does not contain %q", msg, want)
				}
			}
			if tt.notWant != "" && strings.Contains(msg, tt.notWant) {
				t.Errorf("message %q should not contain %q", msg, tt.notWant)
			}
		})
	}
}
