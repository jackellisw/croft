// Package change carries out what a person approved. It is the only part of
// Croft that can change a stack. See docs/decisions/0007-one-place-for-changes.md.
package change

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackellisw/croft/internal/engine"
)

// A Plan is everything Croft would do about one problem.
type Plan struct {
	// ID comes from the rest of the plan, so a different plan has a different one.
	ID string `json:"id"`
	// Problem is the ID of the result that this plan fixes.
	Problem string `json:"problem"`
	// Title says what is wrong, and Say what to do about it.
	Title string        `json:"title"`
	Say   string        `json:"say"`
	Steps []engine.Step `json:"steps"`
	// Undo says what it takes to go back.
	Undo string `json:"undo"`
}

// For makes the plan that fixes a problem. It returns false if only the user can fix it.
func For(problem engine.Result) (Plan, bool) {
	if problem.Fix == nil || len(problem.Fix.Steps) == 0 {
		return Plan{}, false
	}
	p := Plan{
		Problem: problem.ID, Title: problem.Say, Say: problem.Fix.Say, Steps: problem.Fix.Steps,
		Undo: "There is nothing to undo. This changes no files and no settings.",
	}
	data, err := json.Marshal(p)
	if err != nil {
		return Plan{}, false
	}
	sum := sha256.Sum256(data)
	p.ID = hex.EncodeToString(sum[:6])
	return p, true
}

// Plans returns a plan for each problem that Croft can fix.
func Plans(r engine.Report) []Plan {
	var plans []Plan
	for _, problem := range r.Problems() {
		if p, ok := For(problem); ok {
			plans = append(plans, p)
		}
	}
	return plans
}
