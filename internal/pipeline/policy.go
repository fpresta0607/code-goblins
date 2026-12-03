// Package pipeline supplies checked-in policy to the existing no-mistakes engine.
package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

type Reviewer struct {
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

type AutoFix struct {
	Review int `json:"review"`
	Test   int `json:"test"`
	Lint   int `json:"lint"`
	Rebase int `json:"rebase"`
	CI     int `json:"ci"`
}

type Class struct {
	ReviewCycles int `json:"review_cycles"`
}
type Classes struct {
	Ordinary   Class `json:"ordinary"`
	HighRisk   Class `json:"high-risk"`
	Mechanical Class `json:"mechanical"`
}

// A role a version does not name is left out of its JSON and so of its hash:
// the fallback, which no version before 4 names, leaves the hash every older
// frozen snapshot recorded as it was.
type Policy struct {
	Version  int      `json:"version"`
	Primary  Reviewer `json:"primary,omitzero"`
	Reviewer Reviewer `json:"reviewer,omitzero"`
	Fixer    Reviewer `json:"fixer,omitzero"`
	// Fallback is the harness the gate turns to when the primary cannot run.
	// From version 4 every role runs that chain, primary first, and from
	// version 5 both start without the operator's MCP servers. From version 6
	// the policy names no primary: a gate runs on its task's own harness, and
	// the fallback is there only when the operator names one, in full. Version
	// 7 is version 6 whose gate repairs no Test, Lint or CI failure.
	Fallback Reviewer `json:"fallback,omitzero"`
	AutoFix  AutoFix  `json:"auto_fix"`
	Classes  Classes  `json:"classes"`
	// Test, which only version 8 names and only as ChangedFilesTest, has the
	// gate's Test step of a project whose record makes its hosted CI its test
	// evidence run the changed-files check in a light turn. Left out, the
	// step runs the project's local level, as it did before version 8, so
	// taking the field out puts that step back alone.
	Test string `json:"test,omitempty"`
}

// ChangedFilesTest is the one value of Policy.Test.
const ChangedFilesTest = "changed"

// Selection freezes the whole approved policy plus the chosen class at spawn.
// Editing the source later cannot silently change a running task's budget.
type Selection struct {
	Policy       Policy `json:"policy"`
	Class        string `json:"class"`
	ReviewCycles int    `json:"review_cycles"`
	Hash         string `json:"policy_sha256"`
}

func decode(path string, target interface{}) error {
	f, err := fsx.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 65537))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return errors.New("pipeline: invalid JSON or unknown policy field")
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		return errors.New("pipeline: trailing policy data")
	}
	return nil
}

func Load(path string) (Policy, error) {
	var p Policy
	if err := decode(path, &p); err != nil {
		return p, err
	}
	return p, p.Validate()
}

func (p Policy) Validate() error {
	if p.Version < 4 && p.Fallback != (Reviewer{}) {
		return errors.New("pipeline: only a policy from version 4 names a fallback")
	}
	switch p.Version {
	case 1:
		if p.Primary != (Reviewer{}) || p.Reviewer != (Reviewer{"claude", "opus", "high"}) || p.Fixer != (Reviewer{}) {
			return errors.New("pipeline: legacy reviewer must be Claude Opus high")
		}
	case 2:
		want := Reviewer{"codex", "gpt-5.6-sol", "high"}
		if p.Primary != want || p.Reviewer != want || p.Fixer != want {
			return errors.New("pipeline: primary, reviewer and fixer must be Codex gpt-5.6-sol high")
		}
	case 3:
		want := Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
		if p.Primary != want || p.Reviewer != want || p.Fixer != want {
			return errors.New("pipeline: primary, reviewer and fixer must be Codex gpt-6.1-sol xhigh")
		}
	case 4, 5:
		if p.Primary != (Reviewer{"codex", "gpt-6.1-sol", "xhigh"}) || p.Fallback != (Reviewer{Harness: "claude"}) || p.Reviewer != (Reviewer{}) || p.Fixer != (Reviewer{}) {
			return errors.New("pipeline: every role runs Codex gpt-6.1-sol xhigh first and Claude next, so no role names a profile of its own")
		}
	case 6, 7, 8:
		if p.Primary != (Reviewer{}) || p.Reviewer != (Reviewer{}) || p.Fixer != (Reviewer{}) {
			return errors.New("pipeline: from version 6 a gate runs on its task's own harness, so the policy names no primary, reviewer or fixer")
		}
		if p.Fallback != (Reviewer{}) {
			if err := gateProfile(p.Fallback); err != nil {
				return fmt.Errorf("pipeline: the named fallback is refused: %w", err)
			}
		}
	default:
		return errors.New("pipeline: policy version must be 1, 2, 3, 4, 5, 6, 7 or 8")
	}
	if p.Test != "" && (p.Version < 8 || p.Test != ChangedFilesTest) {
		return fmt.Errorf("pipeline: only a policy from version 8 names test, and only as %q", ChangedFilesTest)
	}
	// From version 7 the gate only checks: a Test, Lint or CI failure goes
	// back to the goblin that owns the branch, and only a rebase keeps its
	// automatic follow-up.
	if p.Version < 7 && p.AutoFix != (AutoFix{Review: 0, Test: 1, Lint: 1, Rebase: 1, CI: 1}) {
		return errors.New("pipeline: automatic review must be 0 and test/lint/rebase/ci follow-ups must be 1")
	}
	if p.Version >= 7 && p.AutoFix != (AutoFix{Review: 0, Test: 0, Lint: 0, Rebase: 1, CI: 0}) {
		return errors.New("pipeline: from version 7 automatic review, test, lint and ci must be 0 and the rebase follow-up must be 1")
	}
	if p.Classes != (Classes{Class{2}, Class{3}, Class{2}}) {
		return errors.New("pipeline: review repair budgets must be ordinary 2, high-risk 3, mechanical 2")
	}
	return nil
}

func ValidClass(class string) bool {
	return class == "ordinary" || class == "high-risk" || class == "mechanical"
}

// HandsBack reports whether a failure of step goes back to the goblin that
// owns the branch, which is so from version 7 for Test, Lint and CI, whose
// gate repairs none.
func (p Policy) HandsBack(step string) bool {
	return p.Version >= 7 && (step == "test" || step == "lint" || step == "ci")
}

// IsChangedFilesTest reports whether the gate's Test step of a project whose
// hosted CI is its test evidence runs only the changed-files check.
func (p Policy) IsChangedFilesTest() bool {
	return p.Test == ChangedFilesTest
}

func (p Policy) Select(class string) (Selection, error) {
	if err := p.Validate(); err != nil {
		return Selection{}, err
	}
	var budget int
	switch class {
	case "ordinary":
		budget = p.Classes.Ordinary.ReviewCycles
	case "high-risk":
		budget = p.Classes.HighRisk.ReviewCycles
	case "mechanical":
		budget = p.Classes.Mechanical.ReviewCycles
	default:
		return Selection{}, errors.New("pipeline: class must be ordinary, high-risk, or mechanical")
	}
	var hashPolicy interface{} = p
	if p.Version == 1 {
		hashPolicy = struct {
			Version  int      `json:"version"`
			Reviewer Reviewer `json:"reviewer"`
			AutoFix  AutoFix  `json:"auto_fix"`
			Classes  Classes  `json:"classes"`
		}{p.Version, p.Reviewer, p.AutoFix, p.Classes}
	}
	data, err := json.Marshal(hashPolicy)
	if err != nil {
		return Selection{}, err
	}
	sum := sha256.Sum256(data)
	return Selection{Policy: p, Class: class, ReviewCycles: budget, Hash: hex.EncodeToString(sum[:])}, nil
}

func MigrateSelection(old Selection, current Policy) (Selection, error) {
	if err := old.Validate(); err != nil {
		return Selection{}, err
	}
	if err := current.Validate(); err != nil {
		return Selection{}, err
	}
	if old.Policy == current {
		return old, nil
	}
	// Two policies of one version differ only from version 6, in the fallback
	// the operator names, and from version 8 in its test, which a task takes
	// as it takes a newer version.
	if old.Policy.Version == current.Version && current.Version < 6 {
		return Selection{}, errors.New("pipeline: policy migration requires a newer approved version")
	}
	if old.Policy.Version > current.Version {
		return Selection{}, errors.New("pipeline: unsupported task policy migration")
	}
	next, err := current.Select(old.Class)
	if err != nil {
		return Selection{}, err
	}
	next.ReviewCycles = old.ReviewCycles
	if err := next.Validate(); err != nil {
		return Selection{}, err
	}
	return next, nil
}

func (s Selection) Validate() error {
	want, err := s.Policy.Select(s.Class)
	if err != nil {
		return err
	}
	if want != s {
		return errors.New("pipeline: task policy snapshot does not match its hash and class")
	}
	return nil
}

func (s Selection) Save(path string) error {
	if err := s.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, append(data, '\n'))
}

func LoadSelection(path string) (Selection, error) {
	var s Selection
	if err := decode(path, &s); err != nil {
		return s, err
	}
	return s, s.Validate()
}

func (s Selection) Instruction(id, path string) string {
	roles := "Reviewer is Claude Opus high."
	switch {
	case s.Policy.Version > 5:
		const onItsHarness = "Every gate role runs on this task's own harness: review, its fixes and the Test step with the other steps on the review, fix and verify lanes its spawn chose, and a role it chose no lane for with the task's own model and effort."
		roles = onItsHarness + " The operator names no fallback, so no other harness starts."
		if fallback := s.Policy.Fallback; fallback != (Reviewer{}) {
			roles = fmt.Sprintf("%s The operator named %s %s %s as the fallback, which starts only for a task on another harness and only while it is signed in.", onItsHarness, fallback.Harness, fallback.Model, fallback.Effort)
		}
	case s.Policy.Version > 3:
		roles = fmt.Sprintf("Every gate role runs Codex %s %s first and Claude next. A CEO gate requires the trusted repository primary to inherit that chain or select Codex explicitly.", s.Policy.Primary.Model, s.Policy.Primary.Effort)
	case s.Policy.Version > 1:
		roles = fmt.Sprintf("Global primary, reviewer and review-fixer profiles are Codex %s %s; a CEO gate requires the trusted repository primary to inherit that profile or select Codex explicitly.", s.Policy.Primary.Model, s.Policy.Primary.Effort)
	}
	if s.Policy.Version >= 7 {
		roles += fmt.Sprintf(" The gate repairs no Test, Lint or CI failure: while its run waits at one, goblins pipeline run returns it to you with its findings and log. Fix exactly those findings in one commit on the run's head, changing only files your branch changes or the failure names, then submit it with goblins pipeline validate-authored %s --run <run> --findings <ids>, or for CI with goblins pipeline handback %s --run <run>. A test command given no turn, a run already stopped and any wider correction stay the CEO's.", id, id)
	}
	if s.Policy.IsChangedFilesTest() {
		roles += " For a project whose hosted CI is its test evidence, the gate's Test step runs only the changed-files check in a light turn: go vet of the packages your change touches, each test you added or edited run 3 times, and the policy's guards; CI tests every package before the merge."
	}
	return fmt.Sprintf(" Pipeline policy: read %s. Class %s permits %d review repair cycles, then unresolved. Write the run's intent to a file and use goblins pipeline run %s --intent-file <file>, never the intent on a command line, and goblins pipeline respond %s for gate decisions. Never use --yes, skip a gate, or bypass an exhausted budget with native AXI. %s Shared config changes require an explicit idle config-apply; spawn never changes it.", path, s.Class, s.ReviewCycles, id, id, roles)
}
