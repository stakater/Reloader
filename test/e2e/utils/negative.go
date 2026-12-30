package utils

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2" //nolint:revive,staticcheck
	"github.com/onsi/gomega"
	"k8s.io/client-go/kubernetes"
)

// NegativeWindow is how long a target must stay unchanged after the positive control has
// reloaded. The control proves Reloader has processed the change, so the window only has to
// cover the time between handling two workloads for the same event.
const NegativeWindow = 5 * time.Second

// fingerprintPolling is how often ExpectReloaded and ExpectNotReloaded read fingerprints.
const fingerprintPolling = 250 * time.Millisecond

// Fingerprinter reads a workload's reload fingerprint. Every WorkloadAdapter is one.
type Fingerprinter interface {
	Fingerprint(ctx context.Context, namespace, name string) (string, error)
}

// ReloadProbe records a workload's reload fingerprint before a change, so the test can tell
// afterwards whether Reloader reloaded it. Create it after the workload is ready and BEFORE
// the change that may trigger a reload.
type ReloadProbe struct {
	f         Fingerprinter
	namespace string
	name      string
	before    string
}

// NewReloadProbe records the current reload fingerprint of a workload.
func NewReloadProbe(ctx context.Context, f Fingerprinter, namespace, name string) (*ReloadProbe, error) {
	before, err := f.Fingerprint(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	return &ReloadProbe{f: f, namespace: namespace, name: name, before: before}, nil
}

// String names the workload in failure messages.
func (p *ReloadProbe) String() string {
	return p.namespace + "/" + p.name
}

func (p *ReloadProbe) current(ctx context.Context) (string, error) {
	return p.f.Fingerprint(ctx, p.namespace, p.name)
}

// ExpectReloaded asserts that Reloader reloads the probed workload within ReloadTimeout.
func ExpectReloaded(ctx context.Context, p *ReloadProbe) {
	expectReloaded(ctx, 2, p, ReloadTimeout)
}

// ExpectNotReloaded asserts that target is not reloaded, in a way that can fail.
//
// It first waits for control to be reloaded. The control is a workload that the same change
// (or a change made right after the target's) must reload, so its reload proves that Reloader
// is running and has processed the change. Only then does it assert, for NegativeWindow, that
// target's fingerprint stays the same. If Reloader is slow, down, or not watching, the control
// fails and so does the test.
func ExpectNotReloaded(ctx context.Context, target, control *ReloadProbe) {
	expectNotReloaded(ctx, 2, target, control, ReloadTimeout, NegativeWindow)
}

func expectReloaded(ctx context.Context, offset int, p *ReloadProbe, timeout time.Duration) {
	gomega.EventuallyWithOffset(offset, p.current).WithContext(ctx).
		WithTimeout(timeout).WithPolling(fingerprintPolling).
		ShouldNot(gomega.Equal(p.before), "%s was not reloaded", p)
}

func expectNotReloaded(ctx context.Context, offset int, target, control *ReloadProbe, timeout, window time.Duration) {
	gomega.EventuallyWithOffset(offset, control.current).WithContext(ctx).
		WithTimeout(timeout).WithPolling(fingerprintPolling).
		ShouldNot(gomega.Equal(control.before),
			"positive control %s was not reloaded, so the check that %s was not reloaded proves nothing", control, target)

	gomega.ConsistentlyWithOffset(offset, target.current).WithContext(ctx).
		WithTimeout(window).WithPolling(fingerprintPolling).
		Should(gomega.Equal(target.before), "%s was reloaded but should not have been", target)
}

// MustReloadProbe is NewReloadProbe that fails the test on error.
func MustReloadProbe(ctx context.Context, f Fingerprinter, namespace, name string) *ReloadProbe {
	p, err := NewReloadProbe(ctx, f, namespace, name)
	gomega.ExpectWithOffset(1, err).NotTo(gomega.HaveOccurred(), fmt.Sprintf("recording reload fingerprint of %s/%s", namespace, name))
	return p
}

// NewControlDeployment creates a Deployment to serve as the positive control of a negative
// check, waits until it is ready, deletes it when the test ends, and returns its probe.
// Build it so that the change under test (or a change made right after it) must reload it,
// for example with the auto annotation and envFrom on the same ConfigMap.
func NewControlDeployment(ctx context.Context, client kubernetes.Interface, namespace, name string, opts ...DeploymentOption) *ReloadProbe {
	_, err := CreateDeployment(ctx, client, namespace, name, opts...)
	gomega.ExpectWithOffset(1, err).NotTo(gomega.HaveOccurred(), "creating control Deployment %s/%s", namespace, name)
	DeferCleanup(func() { _ = DeleteDeployment(context.Background(), client, namespace, name) })

	adapter := NewDeploymentAdapter(client)
	gomega.ExpectWithOffset(1, adapter.WaitReady(ctx, namespace, name, WorkloadReadyTimeout)).
		To(gomega.Succeed(), "control Deployment %s/%s not ready", namespace, name)
	return MustReloadProbe(ctx, adapter, namespace, name)
}

// ControlSource says which kind of resource a control pair reloads on.
type ControlSource string

const (
	ControlConfigMap ControlSource = "ConfigMap"
	ControlSecret    ControlSource = "Secret"
)

// NewControlPair creates a ConfigMap or Secret (with the given labels, if any) and a control
// Deployment that reloads on it. Use it when the change under test is one Reloader must ignore
// as a whole (an ignored namespace, resource or label, a labels-only change), so no workload
// can serve as a control for that same change.
//
// Make the change under test first, then call the returned trigger: it changes the control's
// resource, which Reloader must see. Its reload proves Reloader was running and watching
// after the change under test.
func NewControlPair(ctx context.Context, client kubernetes.Interface, namespace string, source ControlSource, labels map[string]string) (*ReloadProbe, func()) {
	resource := RandName("control-src")
	var err error
	var opt DeploymentOption
	switch source {
	case ControlSecret:
		_, err = CreateSecretFromStrings(ctx, client, namespace, resource, map[string]string{"k": "v0"}, nil)
		opt = WithSecretEnvFrom(resource)
		DeferCleanup(func() { _ = DeleteSecret(context.Background(), client, namespace, resource) })
	default:
		_, err = CreateConfigMapWithLabels(ctx, client, namespace, resource, map[string]string{"k": "v0"}, labels, nil)
		opt = WithConfigMapEnvFrom(resource)
		DeferCleanup(func() { _ = DeleteConfigMap(context.Background(), client, namespace, resource) })
	}
	gomega.ExpectWithOffset(1, err).NotTo(gomega.HaveOccurred(), "creating control %s %s/%s", source, namespace, resource)

	probe := NewControlDeployment(ctx, client, namespace, RandName("control"), opt, WithAnnotations(BuildAutoTrueAnnotation()))

	trigger := func() {
		var err error
		if source == ControlSecret {
			err = UpdateSecretFromStrings(ctx, client, namespace, resource, map[string]string{"k": "v1"})
		} else {
			err = UpdateConfigMap(ctx, client, namespace, resource, map[string]string{"k": "v1"})
		}
		gomega.ExpectWithOffset(1, err).NotTo(gomega.HaveOccurred(), "changing control %s %s/%s", source, namespace, resource)
	}
	return probe, trigger
}
