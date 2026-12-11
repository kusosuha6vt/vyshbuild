package analysis

import (
	"fmt"
	"strings"
)

// Check defines a single pluggable build-readiness heuristic.
type Check interface {
	Name() string
	RequiresArchive() bool
	Run(file SubmittedFile) CheckResult
}

// Analyzer executes a list of heuristic checks and aggregates the final build verdict.
type Analyzer struct {
	checks []Check
}

// NewAnalyzer builds an Analyzer from an explicit list of checks.
func NewAnalyzer(checks []Check) *Analyzer {
	copied := make([]Check, len(checks))
	copy(copied, checks)
	return &Analyzer{checks: copied}
}

// Analyze runs every configured check and produces results, final status, and summary.
func (a *Analyzer) Analyze(file SubmittedFile) ([]CheckResult, BuildStatus, string) {
	results := make([]CheckResult, 0, len(a.checks))
	archiveReady := file.Readable && countNonDirFiles(file.Entries) > 0

	for _, chk := range a.checks {
		if chk.RequiresArchive() && !archiveReady {
			results = append(results, CheckResult{
				Name:    chk.Name(),
				Status:  CheckStatusSkipped,
				Details: "Skipped because archive could not be inspected",
			})
			continue
		}
		results = append(results, chk.Run(file))
	}

	status := BuildStatusSuccess
	failedNames := make([]string, 0)
	warnings := 0
	for _, r := range results {
		switch r.Status {
		case CheckStatusFailed:
			status = BuildStatusFailed
			failedNames = append(failedNames, r.Name)
		case CheckStatusWarning:
			warnings++
		}
	}

	var summary string
	switch {
	case status == BuildStatusFailed:
		summary = "Build failed: " + strings.Join(failedNames, ", ")
	case warnings > 0:
		summary = fmt.Sprintf("Build succeeded with %d warning(s)", warnings)
	default:
		summary = fmt.Sprintf("All %d checks passed", len(results))
	}

	return results, status, summary
}
