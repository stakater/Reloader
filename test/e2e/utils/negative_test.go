package utils

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/onsi/gomega"
)

// fakeFingerprints serves a fingerprint per workload name that a test can change at any time.
type fakeFingerprints struct {
	mu     sync.Mutex
	values map[string]string
}

func (f *fakeFingerprints) Fingerprint(_ context.Context, _, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[name], nil
}

func (f *fakeFingerprints) set(name, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[name] = value
}

// The negative check must fail unless the control reloads AND the target stays unchanged.
func TestExpectNotReloaded(t *testing.T) {
	const (
		timeout = 600 * time.Millisecond
		window  = 600 * time.Millisecond
		soon    = 100 * time.Millisecond
	)

	tests := []struct {
		name          string
		controlReload bool          // the control's fingerprint changes
		targetReload  time.Duration // >0: the target's fingerprint changes after this delay
		wantFailure   bool
	}{
		{name: "control reloads, target unchanged", controlReload: true, wantFailure: false},
		{name: "Reloader does nothing: control never reloads", controlReload: false, wantFailure: true},
		{name: "target reloaded with the control", controlReload: true, targetReload: soon, wantFailure: true},
		{name: "target reloaded late, inside the window", controlReload: true, targetReload: timeout / 2, wantFailure: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gomega.RegisterTestingT(t) // the helpers assert through the global Gomega
			g := gomega.NewWithT(t)
			ctx := context.Background()
			f := &fakeFingerprints{values: map[string]string{"target": "t0", "control": "c0"}}
			target, err := NewReloadProbe(ctx, f, "ns", "target")
			g.Expect(err).NotTo(gomega.HaveOccurred())
			control, err := NewReloadProbe(ctx, f, "ns", "control")
			g.Expect(err).NotTo(gomega.HaveOccurred())

			if tt.controlReload {
				time.AfterFunc(soon, func() { f.set("control", "c1") })
			}
			if tt.targetReload > 0 {
				time.AfterFunc(soon+tt.targetReload, func() { f.set("target", "t1") })
			}

			failures := gomega.InterceptGomegaFailures(func() {
				expectNotReloaded(ctx, 1, target, control, timeout, window)
			})
			if tt.wantFailure {
				g.Expect(failures).NotTo(gomega.BeEmpty(), "the negative check passed but should have failed")
			} else {
				g.Expect(failures).To(gomega.BeEmpty())
			}
		})
	}
}

func TestExpectReloaded(t *testing.T) {
	tests := []struct {
		name        string
		reload      bool
		wantFailure bool
	}{
		{name: "reloaded", reload: true, wantFailure: false},
		{name: "not reloaded", reload: false, wantFailure: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gomega.RegisterTestingT(t) // the helpers assert through the global Gomega
			g := gomega.NewWithT(t)
			ctx := context.Background()
			f := &fakeFingerprints{values: map[string]string{"w": "a"}}
			p, err := NewReloadProbe(ctx, f, "ns", "w")
			g.Expect(err).NotTo(gomega.HaveOccurred())
			if tt.reload {
				time.AfterFunc(100*time.Millisecond, func() { f.set("w", "b") })
			}
			failures := gomega.InterceptGomegaFailures(func() {
				expectReloaded(ctx, 1, p, 600*time.Millisecond)
			})
			if tt.wantFailure {
				g.Expect(failures).NotTo(gomega.BeEmpty(), "the check passed but the workload was not reloaded")
			} else {
				g.Expect(failures).To(gomega.BeEmpty())
			}
		})
	}
}
