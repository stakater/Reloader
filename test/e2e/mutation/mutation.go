// Package mutation evaluates an e2e run against a deliberately broken Reloader (a mutant).
//
// Against a mutant every test must fail, and it must fail in its own It, where its
// assertions are. A test that passes cannot catch that kind of bug. A failure in setup or
// teardown proves nothing about the test's assertions. Both make the check fail.
package mutation

import (
	"sort"

	"github.com/onsi/ginkgo/v2/types"
)

// Result is the outcome of a mutation run.
type Result struct {
	// Killed counts the tests that failed in their own It.
	Killed int
	// Survived lists the tests that passed against the mutant.
	Survived []string
	// Inconclusive lists the tests, or suite nodes, that failed outside an It.
	Inconclusive []string
}

// OK reports whether the suite caught the mutant: at least one test ran and failed in its
// own It, none passed, and none failed elsewhere.
func (r Result) OK() bool {
	return r.Killed > 0 && len(r.Survived) == 0 && len(r.Inconclusive) == 0
}

// Evaluate classifies every spec of a Ginkgo JSON report from a mutation run.
// Skipped specs (filtered by label) and pending specs are ignored.
func Evaluate(reports []types.Report) Result {
	var r Result
	for _, report := range reports {
		for _, spec := range report.SpecReports {
			failed := spec.State.Is(types.SpecStateFailureStates)
			switch {
			case spec.LeafNodeType != types.NodeTypeIt:
				if failed {
					r.Inconclusive = append(r.Inconclusive, nodeName(spec))
				}
			case spec.State == types.SpecStatePassed:
				r.Survived = append(r.Survived, spec.FullText())
			case failed && spec.Failure.FailureNodeType == types.NodeTypeIt:
				r.Killed++
			case failed:
				r.Inconclusive = append(r.Inconclusive, spec.FullText())
			}
		}
	}
	sort.Strings(r.Survived)
	sort.Strings(r.Inconclusive)
	return r
}

func nodeName(spec types.SpecReport) string {
	name := "[" + spec.LeafNodeType.String() + "]"
	if spec.LeafNodeText != "" {
		name += " " + spec.LeafNodeText
	}
	return name
}
