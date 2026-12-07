// Command mutation-check reads the Ginkgo JSON report of an e2e run against a mutant
// (E2E_MUTANT) and fails unless every test failed in its own It. See package mutation.
//
//	go run ./test/e2e/cmd/mutation-check REPORT.json
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/onsi/ginkgo/v2/types"

	"github.com/stakater/Reloader/test/e2e/mutation"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: mutation-check REPORT.json")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading report: %v\n", err)
		os.Exit(2)
	}
	var reports []types.Report
	if err := json.Unmarshal(data, &reports); err != nil {
		fmt.Fprintf(os.Stderr, "parsing report: %v\n", err)
		os.Exit(2)
	}

	r := mutation.Evaluate(reports)
	fmt.Printf("mutation check: %d tests caught the mutant, %d survived, %d inconclusive\n",
		r.Killed, len(r.Survived), len(r.Inconclusive))
	for _, s := range r.Survived {
		fmt.Printf("  SURVIVED (passed against the mutant, cannot catch this bug): %s\n", s)
	}
	for _, s := range r.Inconclusive {
		fmt.Printf("  INCONCLUSIVE (failed outside its It, assertions not exercised): %s\n", s)
	}
	if !r.OK() {
		if r.Killed == 0 {
			fmt.Println("  no test failed in its own It: did the suite run?")
		}
		os.Exit(1)
	}
	fmt.Println("mutation check passed: every test fails against the mutant")
}
