package mutation

import (
	"strings"
	"testing"

	"github.com/onsi/ginkgo/v2/types"
)

func it(text string, state types.SpecState, failedIn types.NodeType) types.SpecReport {
	return types.SpecReport{
		ContainerHierarchyTexts: []string{"Suite"},
		LeafNodeType:            types.NodeTypeIt,
		LeafNodeText:            text,
		State:                   state,
		Failure:                 types.Failure{FailureNodeType: failedIn},
	}
}

func suite(specs ...types.SpecReport) []types.Report {
	return []types.Report{{SuiteDescription: "Suite", SpecReports: specs}}
}

func TestEvaluate(t *testing.T) {
	tests := []struct {
		name         string
		reports      []types.Report
		killed       int
		survived     []string
		inconclusive []string
		ok           bool
	}{
		{
			name: "every test failed in its own It: the suite catches the mutant",
			reports: suite(
				it("reloads", types.SpecStateFailed, types.NodeTypeIt),
				it("does not reload", types.SpecStateFailed, types.NodeTypeIt),
			),
			killed: 2, ok: true,
		},
		{
			name: "a test that passes against the mutant survived",
			reports: suite(
				it("reloads", types.SpecStateFailed, types.NodeTypeIt),
				it("weak negative", types.SpecStatePassed, types.NodeTypeInvalid),
			),
			killed: 1, survived: []string{"Suite weak negative"},
		},
		{
			name: "a failure in setup proves nothing about the test's assertions",
			reports: suite(
				it("reloads", types.SpecStateFailed, types.NodeTypeIt),
				it("setup broke", types.SpecStateFailed, types.NodeTypeBeforeEach),
			),
			killed: 1, inconclusive: []string{"Suite setup broke"},
		},
		{
			name: "a failed suite setup node is inconclusive",
			reports: suite(
				types.SpecReport{LeafNodeType: types.NodeTypeSynchronizedBeforeSuite, State: types.SpecStateFailed},
				it("never ran", types.SpecStateSkipped, types.NodeTypeInvalid),
			),
			inconclusive: []string{"[SynchronizedBeforeSuite]"},
		},
		{
			name: "skipped and pending specs are ignored",
			reports: suite(
				it("reloads", types.SpecStateFailed, types.NodeTypeIt),
				it("filtered", types.SpecStateSkipped, types.NodeTypeInvalid),
				it("pending", types.SpecStatePending, types.NodeTypeInvalid),
			),
			killed: 1, ok: true,
		},
		{
			name:    "nothing ran: not a pass",
			reports: suite(it("filtered", types.SpecStateSkipped, types.NodeTypeInvalid)),
		},
		{
			name: "a timed-out It counts as killed",
			reports: suite(
				it("slow", types.SpecStateTimedout, types.NodeTypeIt),
			),
			killed: 1, ok: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Evaluate(tt.reports)
			if r.Killed != tt.killed {
				t.Errorf("killed = %d, want %d", r.Killed, tt.killed)
			}
			if strings.Join(r.Survived, "|") != strings.Join(tt.survived, "|") {
				t.Errorf("survived = %q, want %q", r.Survived, tt.survived)
			}
			if strings.Join(r.Inconclusive, "|") != strings.Join(tt.inconclusive, "|") {
				t.Errorf("inconclusive = %q, want %q", r.Inconclusive, tt.inconclusive)
			}
			if r.OK() != tt.ok {
				t.Errorf("OK() = %v, want %v", r.OK(), tt.ok)
			}
		})
	}
}
