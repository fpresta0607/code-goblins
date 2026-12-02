package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Defects names each finding among ids that only the CEO accepts while its
// run's review repair cycles remain, with why: one whose severity is neither
// info nor warning, one raised in a correctness, security or regression
// category, and one with the failing input of a concrete failure (issue
// 3168). An ID no finding has is left to the exact-IDs rule.
func Defects(gate Gate, ids []string) ([]string, error) {
	var report struct {
		Findings []finding `json:"findings"`
	}
	if err := json.Unmarshal([]byte(gate.Findings), &report); err != nil {
		return nil, errors.New("pipeline: missing or invalid findings evidence")
	}
	var defects []string
	for _, f := range report.Findings {
		if !slices.Contains(ids, f.ID) {
			continue
		}
		category := strings.ToLower(f.Category)
		switch {
		case f.Severity == "":
			defects = append(defects, f.ID+" with no severity")
		case f.Severity != "info" && f.Severity != "warning":
			defects = append(defects, fmt.Sprintf("%s at %s severity", f.ID, f.Severity))
		case strings.Contains(category, "correctness") || strings.Contains(category, "security") || strings.Contains(category, "regression"):
			defects = append(defects, f.ID+" raised as "+f.Category)
		case f.FailingInput != "":
			defects = append(defects, f.ID+" with a failing input")
		}
	}
	return defects, nil
}
