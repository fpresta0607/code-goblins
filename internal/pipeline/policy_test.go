package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The checked-in policy is version 8: a gate on its task's own harness, as
// under version 6, that repairs no Test, Lint or CI failure and still rebases,
// as under version 7, and whose Test step runs the changed-files check.
func TestCheckedInPolicyIsVersionEightWhoseGateOnlyChecksTheChangedFiles(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "pipeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var policy map[string]json.RawMessage
	if err := json.Unmarshal(data, &policy); err != nil {
		t.Fatal(err)
	}
	var autoFix AutoFix
	if err := json.Unmarshal(policy["auto_fix"], &autoFix); err != nil {
		t.Fatal(err)
	}
	if string(policy["version"]) != "8" || autoFix != (AutoFix{Review: 0, Test: 0, Lint: 0, Rebase: 1, CI: 0}) || string(policy["test"]) != `"changed"` {
		t.Fatalf("policy=%s, want v8 with review, test, lint and ci at 0, rebase at 1 and the changed-files test", data)
	}
	// A gate runs on its task's own harness, so no role names a profile.
	for _, role := range []string{"primary", "reviewer", "fixer", "fallback"} {
		if _, ok := policy[role]; ok {
			t.Fatalf("policy names the %s role: %s", role, data)
		}
	}
}

func TestVersionsSevenAndEightAcceptOnlyAGateThatRepairsNothingButARebase(t *testing.T) {
	policy := testPolicy(t)
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Policy){
		"a test follow-up":         func(p *Policy) { p.AutoFix.Test = 1 },
		"a lint follow-up":         func(p *Policy) { p.AutoFix.Lint = 1 },
		"a ci follow-up":           func(p *Policy) { p.AutoFix.CI = 1 },
		"a review fixer":           func(p *Policy) { p.AutoFix.Review = 1 },
		"no rebase follow-up":      func(p *Policy) { p.AutoFix.Rebase = 0 },
		"version 6's follow-ups":   func(p *Policy) { p.AutoFix = versionSix(t, Reviewer{}).AutoFix },
		"version 7's in v6":        func(p *Policy) { p.Version = 6 },
		"a primary":                func(p *Policy) { p.Primary = Reviewer{"codex", "gpt-6.1-sol", "xhigh"} },
		"a fallback with no model": func(p *Policy) { p.Fallback = Reviewer{Harness: "codex"} },
		"an unknown version 9":     func(p *Policy) { p.Version = 9 },
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy
			change(&changed)
			if err := changed.Validate(); err == nil {
				t.Fatalf("unapproved policy accepted: %+v", changed)
			}
		})
	}
	named := policy
	named.Fallback = Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
	if err := named.Validate(); err != nil {
		t.Fatalf("a named fallback refused under version 8: %v", err)
	}
	seven := policy
	seven.Version, seven.Test = 7, ""
	if err := seven.Validate(); err != nil {
		t.Fatalf("version 7 refused: %v", err)
	}
}

// Only version 8 names the Test step's changed-files check, and only by its
// one value, and a policy without it hashes as it did before the field
// existed, so every frozen version 7 snapshot keeps its hash.
func TestOnlyVersionEightNamesTheChangedFilesTest(t *testing.T) {
	for _, row := range []struct {
		name       string
		version    int
		test       string
		isAccepted bool
	}{
		{"version 8 with it", 8, "changed", true},
		{"version 8 without it", 8, "", true},
		{"version 8 with another value", 8, "affected", false},
		{"version 7 with it", 7, "changed", false},
		{"version 6 with it", 6, "changed", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			// Arrange
			policy := testPolicy(t)
			policy.Version, policy.Test = row.version, row.test
			if row.version == 6 {
				policy.AutoFix = versionSix(t, Reviewer{}).AutoFix
			}

			// Act
			err := policy.Validate()

			// Assert
			if (err == nil) != row.isAccepted {
				t.Fatalf("Validate() = %v; want accepted %v", err, row.isAccepted)
			}
			if row.isAccepted && policy.IsChangedFilesTest() != (row.test == ChangedFilesTest) {
				t.Fatalf("IsChangedFilesTest() = %v for test %q", policy.IsChangedFilesTest(), row.test)
			}
		})
	}
	seven := testPolicy(t)
	seven.Version, seven.Test = 7, ""
	data, err := json.Marshal(seven)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"test":"`) {
		t.Fatalf("a policy without the field marshals it: %s", data)
	}
}

// The run instruction names the changed-files check only under a policy that
// names it.
func TestTheInstructionNamesTheChangedFilesCheckOnlyWhenThePolicyDoes(t *testing.T) {
	for _, test := range []string{"changed", ""} {
		policy := testPolicy(t)
		policy.Test = test
		selection, err := policy.Select("ordinary")
		if err != nil {
			t.Fatal(err)
		}
		instruction := selection.Instruction("task", "pipeline.json")
		if strings.Contains(instruction, "each test you added or edited run 3 times") != (test != "") {
			t.Fatalf("test %q gives the instruction %q", test, instruction)
		}
	}
}

func TestMigrateSelectionPreservesClassAndReviewCycleCap(t *testing.T) {
	legacy := Policy{
		Version:  1,
		Reviewer: Reviewer{Harness: "claude", Model: "opus", Effort: "high"},
		AutoFix:  AutoFix{Review: 0, Test: 1, Lint: 1, Rebase: 1, CI: 1},
		Classes:  Classes{Ordinary: Class{ReviewCycles: 2}, HighRisk: Class{ReviewCycles: 3}, Mechanical: Class{ReviewCycles: 2}},
	}
	previous := legacy
	previous.Version = 2
	previous.Primary = Reviewer{"codex", "gpt-5.6-sol", "high"}
	previous.Reviewer, previous.Fixer = previous.Primary, previous.Primary
	current := previous
	current.Version = 3
	current.Primary = Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
	current.Reviewer, current.Fixer = current.Primary, current.Primary
	chain := Policy{Version: 4, Primary: current.Primary, Fallback: Reviewer{Harness: "claude"}, AutoFix: legacy.AutoFix, Classes: legacy.Classes}
	quiet := chain
	quiet.Version = 5
	own := versionSix(t, Reviewer{})
	named := own
	named.Fallback = Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
	checks := testPolicy(t)
	for _, transition := range []struct {
		name     string
		from, to Policy
	}{
		{"v1-to-v2", legacy, previous},
		{"v1-to-v3", legacy, current},
		{"v2-to-v3", previous, current},
		{"v1-to-v4", legacy, chain},
		{"v2-to-v4", previous, chain},
		{"v3-to-v4", current, chain},
		{"v3-to-v5", current, quiet},
		{"v4-to-v5", chain, quiet},
		{"v1-to-v7", legacy, checks},
		{"v5-to-v6", quiet, own},
		{"v5-to-v7", quiet, checks},
		{"v6-to-v7", own, checks},
		{"v6-with-a-fallback-to-v7", named, checks},
	} {
		for _, class := range []string{"ordinary", "high-risk", "mechanical"} {
			t.Run(transition.name+"/"+class, func(t *testing.T) {
				old, err := transition.from.Select(class)
				if err != nil {
					t.Fatal(err)
				}
				migrated, err := MigrateSelection(old, transition.to)
				if err != nil {
					t.Fatal(err)
				}
				if migrated.Policy != transition.to || migrated.Class != old.Class || migrated.ReviewCycles != old.ReviewCycles || migrated.Hash == old.Hash {
					t.Fatalf("migrated=%+v old=%+v", migrated, old)
				}
				if _, err := MigrateSelection(migrated, transition.from); err == nil {
					t.Fatal("backward migration accepted")
				}
				old.ReviewCycles++
				if _, err := MigrateSelection(old, transition.to); err == nil {
					t.Fatal("tampered frozen repair cap accepted")
				}
			})
		}
	}
}

func TestVersionThreeRequiresTheAvailableProfileForEveryRole(t *testing.T) {
	policy := versionFive()
	policy.Version = 3
	policy.Primary = Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
	policy.Reviewer, policy.Fixer = policy.Primary, policy.Primary
	policy.Fallback = Reviewer{}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"primary", "reviewer", "fixer"} {
		for _, profile := range []Reviewer{{"claude", "gpt-6.1-sol", "xhigh"}, {"codex", "gpt-5.6-sol", "xhigh"}, {"codex", "gpt-6.1-sol", "high"}} {
			t.Run(role+"/"+profile.Harness+"/"+profile.Model+"/"+profile.Effort, func(t *testing.T) {
				changed := policy
				switch role {
				case "primary":
					changed.Primary = profile
				case "reviewer":
					changed.Reviewer = profile
				case "fixer":
					changed.Fixer = profile
				}
				if err := changed.Validate(); err == nil {
					t.Fatal("unapproved role profile accepted")
				}
			})
		}
	}
	selection, err := policy.Select("ordinary")
	if err != nil {
		t.Fatal(err)
	}
	if instruction := selection.Instruction("task", "snapshot"); !strings.Contains(instruction, "Codex gpt-6.1-sol xhigh") || strings.Contains(instruction, "Claude") {
		t.Fatalf("instruction does not name the frozen available profile: %s", instruction)
	}
}

func TestChainVersionsRequireCodexFirstAndClaudeNext(t *testing.T) {
	for _, version := range []int{4, 5} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			policy := versionFive()
			policy.Version = version
			testChainPolicyRequiresCodexFirstAndClaudeNext(t, policy)
		})
	}
}

func testChainPolicyRequiresCodexFirstAndClaudeNext(t *testing.T, policy Policy) {
	t.Helper()
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	codex := Reviewer{"codex", "gpt-6.1-sol", "xhigh"}
	for name, change := range map[string]func(*Policy){
		"no fallback":          func(p *Policy) { p.Fallback = Reviewer{} },
		"codex as fallback":    func(p *Policy) { p.Fallback = Reviewer{Harness: "codex"} },
		"pinned claude model":  func(p *Policy) { p.Fallback.Model = "opus" },
		"pinned claude effort": func(p *Policy) { p.Fallback.Effort = "high" },
		"claude first":         func(p *Policy) { p.Primary, p.Fallback = Reviewer{Harness: "claude"}, codex },
		"older codex model":    func(p *Policy) { p.Primary.Model = "gpt-5.6-sol" },
		"pinned reviewer":      func(p *Policy) { p.Reviewer = codex },
		"pinned fixer":         func(p *Policy) { p.Fixer = codex },
		"v3 with a fallback":   func(p *Policy) { p.Version, p.Reviewer, p.Fixer = 3, codex, codex },
		"v2 with a fallback": func(p *Policy) {
			p.Version, p.Primary, p.Reviewer, p.Fixer = 2, Reviewer{"codex", "gpt-5.6-sol", "high"}, Reviewer{"codex", "gpt-5.6-sol", "high"}, Reviewer{"codex", "gpt-5.6-sol", "high"}
		},
		"v1 with a fallback":    func(p *Policy) { p.Version, p.Primary, p.Reviewer = 1, Reviewer{}, Reviewer{"claude", "opus", "high"} },
		"an unknown version 6":  func(p *Policy) { p.Version = 6 },
		"a raised review fixer": func(p *Policy) { p.AutoFix.Review = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy
			change(&changed)
			if err := changed.Validate(); err == nil {
				t.Fatalf("unapproved policy accepted: %+v", changed)
			}
		})
	}
	selection, err := policy.Select("ordinary")
	if err != nil {
		t.Fatal(err)
	}
	if instruction := selection.Instruction("task", "snapshot"); !strings.Contains(instruction, "Codex gpt-6.1-sol xhigh first and Claude next") {
		t.Fatalf("instruction does not name the frozen chain: %s", instruction)
	}
}

func TestLoadSelectionAcceptsFrozenVersionThreeHash(t *testing.T) {
	const snapshot = `{
  "policy": {
    "version": 3,
    "primary": {"harness": "codex", "model": "gpt-6.1-sol", "effort": "xhigh"},
    "reviewer": {"harness": "codex", "model": "gpt-6.1-sol", "effort": "xhigh"},
    "fixer": {"harness": "codex", "model": "gpt-6.1-sol", "effort": "xhigh"},
    "auto_fix": {"review": 0, "test": 1, "lint": 1, "rebase": 1, "ci": 1},
    "classes": {
      "ordinary": {"review_cycles": 2},
      "high-risk": {"review_cycles": 3},
      "mechanical": {"review_cycles": 2}
    }
  },
  "class": "mechanical",
  "review_cycles": 2,
  "policy_sha256": "90c328c1dfc4b537005c248190045752b67c9ca3d8baa1650dacec0807dce332"
}`
	path := filepath.Join(t.TempDir(), "pipeline.json")
	if err := os.WriteFile(path, []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	selection, err := LoadSelection(path)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Policy.Version != 3 || selection.Class != "mechanical" || selection.ReviewCycles != 2 {
		t.Fatalf("selection=%+v", selection)
	}
}

func TestLoadSelectionAcceptsFrozenVersionTwoHash(t *testing.T) {
	const snapshot = `{
  "policy": {
    "version": 2,
    "primary": {"harness": "codex", "model": "gpt-5.6-sol", "effort": "high"},
    "reviewer": {"harness": "codex", "model": "gpt-5.6-sol", "effort": "high"},
    "fixer": {"harness": "codex", "model": "gpt-5.6-sol", "effort": "high"},
    "auto_fix": {"review": 0, "test": 1, "lint": 1, "rebase": 1, "ci": 1},
    "classes": {
      "ordinary": {"review_cycles": 2},
      "high-risk": {"review_cycles": 3},
      "mechanical": {"review_cycles": 2}
    }
  },
  "class": "high-risk",
  "review_cycles": 3,
  "policy_sha256": "f0c14764124b013193051b95407f2c4c72c052714798df2c51bb36f3167d980a"
}`
	path := filepath.Join(t.TempDir(), "pipeline.json")
	if err := os.WriteFile(path, []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	selection, err := LoadSelection(path)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Policy.Version != 2 || selection.Class != "high-risk" || selection.ReviewCycles != 3 {
		t.Fatalf("selection=%+v", selection)
	}
}

func TestLoadSelectionAcceptsFrozenVersionOneHash(t *testing.T) {
	const snapshot = `{
  "policy": {
    "version": 1,
    "reviewer": {"harness": "claude", "model": "opus", "effort": "high"},
    "auto_fix": {"review": 0, "test": 1, "lint": 1, "rebase": 1, "ci": 1},
    "classes": {
      "ordinary": {"review_cycles": 2},
      "high-risk": {"review_cycles": 3},
      "mechanical": {"review_cycles": 2}
    }
  },
  "class": "ordinary",
  "review_cycles": 2,
  "policy_sha256": "aa8eb7346aef93bd82a88cf6fad446a46c9f6abaebc2c40b700ee7c607d313e5"
}`
	path := filepath.Join(t.TempDir(), "pipeline.json")
	if err := os.WriteFile(path, []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	selection, err := LoadSelection(path)
	if err != nil {
		t.Fatal(err)
	}
	if selection.Policy.Version != 1 || selection.Class != "ordinary" || selection.ReviewCycles != 2 {
		t.Fatalf("selection=%+v", selection)
	}
}

func TestCheckedInPolicyAndSnapshot(t *testing.T) {
	p, err := Load(filepath.Join("..", "..", "config", "pipeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	for class, want := range map[string]int{"ordinary": 2, "mechanical": 2, "high-risk": 3} {
		s, err := p.Select(class)
		if err != nil || s.ReviewCycles != want {
			t.Fatalf("%s: %+v %v", class, s, err)
		}
		path := filepath.Join(t.TempDir(), "pipeline.json")
		if err := s.Save(path); err != nil {
			t.Fatal(err)
		}
		got, err := LoadSelection(path)
		if err != nil || got != s {
			t.Fatalf("snapshot: %+v %v", got, err)
		}
	}
	if _, err := p.Select("unknown"); err == nil {
		t.Fatal("unknown class accepted")
	}
}

func TestPolicyRejectsInvalidInput(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "pipeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		string(data) + `{}`, strings.Replace(string(data), `"version": 8`, `"version": 6`, 1),
		strings.Replace(string(data), `"version": 8`, `"typo": 8`, 1),
		strings.Replace(string(data), `"version": 8`, `"version": 7`, 1),
		strings.Replace(string(data), `"test": "changed"`, `"test": "every package"`, 1),
		strings.Replace(string(data), `"auto_fix"`, `"fallbacks": {}, "auto_fix"`, 1),
		strings.Replace(string(data), `"auto_fix"`, `"primary": {"harness": "codex", "model": "gpt-6.1-sol", "effort": "xhigh"}, "auto_fix"`, 1),
		strings.Replace(string(data), `"review_cycles": 2`, `"review_cycles": 10`, 1),
		strings.Replace(string(data), `"review": 0`, `"review": 10`, 1),
		strings.Replace(string(data), `"test": 0`, `"test": 1`, 1),
		strings.Replace(string(data), `"lint": 0`, `"lint": 1`, 1),
		strings.Replace(string(data), `"ci": 0`, `"ci": 1`, 1),
		strings.Replace(string(data), `"rebase": 1`, `"rebase": 0`, 1),
	} {
		if input == string(data) {
			t.Fatal("a case changed nothing in the checked-in policy, so it tests nothing")
		}
		path := filepath.Join(t.TempDir(), "policy.json")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatal("invalid policy accepted")
		}
	}
}
