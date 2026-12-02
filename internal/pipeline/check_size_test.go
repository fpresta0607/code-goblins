package pipeline

import (
	"path"
	"testing"
)

func changed(files ...ChangedFile) BranchSize {
	size := BranchSize{Files: files}
	for _, file := range files {
		size.Lines += file.Lines
	}
	return size
}

func TestSizeChecksSizesAChangeByTheFilesItTouches(t *testing.T) {
	for _, test := range []struct {
		name     string
		changes  BranchSize
		project  map[string][]string
		want     Size
		wantRule string
	}{
		{"documentation only", changed(ChangedFile{"README.md", 40}, ChangedFile{"docs/pipeline/guide.html", 300}), nil, Light, "docs"},
		{"tests only", changed(ChangedFile{"internal/spawn/spawn_test.go", 400}, ChangedFile{"frontend/src/board.test.tsx", 90}, ChangedFile{"tests/test_cli.py", 12}, ChangedFile{"internal/gatetest/testdata/plan.json", 30}), nil, Light, "tests"},
		{"documentation and tests", changed(ChangedFile{"docs/pipeline.md", 20}, ChangedFile{"internal/spawn/spawn_test.go", 40}), nil, Light, "docs-and-tests"},
		{"a small change of code with its tests and documentation", changed(ChangedFile{"internal/spawn/spawn_test.go", 600}, ChangedFile{"internal/spawn/spawn.go", 30}, ChangedFile{"docs/spawn.md", 20}, ChangedFile{"config/verify.json", 2}), nil, Light, "small"},
		{"code at the small limit", changed(ChangedFile{"internal/spawn/spawn.go", SmallChangeLines}), nil, Light, "small"},
		{"code past the small limit", changed(ChangedFile{"internal/spawn/spawn.go", SmallChangeLines - 10}, ChangedFile{"internal/fleet/queued.go", 11}), nil, Full, "larger"},
		{"documentation with a larger change of code takes the larger size", changed(ChangedFile{"docs/spawn.md", 5}, ChangedFile{"internal/spawn/spawn.go", 200}), nil, Full, "larger"},
		{"credentials, one line", changed(ChangedFile{"internal/auth/vault.go", 1}), nil, Strongest, "credentials"},
		{"a test of credentials", changed(ChangedFile{"internal/browserlogin/login_test.go", 3}), nil, Strongest, "credentials"},
		{"merging", changed(ChangedFile{"internal/landing/batch.go", 2}), nil, Strongest, "merging"},
		{"money", changed(ChangedFile{"internal/usage/billing.go", 2}), nil, Strongest, "money"},
		{"production by its workflows", changed(ChangedFile{".github/workflows/ci.yml", 1}), nil, Strongest, "production"},
		{"production by its image", changed(ChangedFile{"Dockerfile", 1}), nil, Strongest, "production"},
		{"documentation with production takes the larger size", changed(ChangedFile{"docs/spawn.md", 300}, ChangedFile{"scripts/deploy.ps1", 1}), nil, Strongest, "production"},
		{"a name of another case", changed(ChangedFile{"Internal/OAuth/Client.go", 1}), nil, Strongest, "credentials"},
		{"a project's own production path", changed(ChangedFile{"services/api/main.go", 4}), map[string][]string{"production": {"services/api/"}}, Strongest, "production"},
		{"a project's own rule", changed(ChangedFile{"db/schema/0042_users.sql", 4}), map[string][]string{"schema": {"*.sql"}}, Strongest, "schema"},
		{"a project's path anchored at the top", changed(ChangedFile{"internal/ops/run.go", 4}), map[string][]string{"production": {"/ops"}}, Light, "small"},
		{"a project's path anchored at the top, matched", changed(ChangedFile{"ops/run.go", 4}), map[string][]string{"production": {"/ops"}}, Strongest, "production"},
		{"no file counted", changed(), nil, Full, "unsized"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got := SizeChecks(test.changes, test.project)

			// Assert
			if got.Size != test.want || got.Rule != test.wantRule || got.Why == "" {
				t.Errorf("SizeChecks = %+v, want %s by rule %s with why", got, test.want, test.wantRule)
			}
		})
	}
}

func TestEveryRiskPathIsAPatternPathMatchReads(t *testing.T) {
	for _, rule := range riskRules {
		for _, pattern := range rule.paths {
			if _, err := path.Match(pattern, ""); err != nil {
				t.Errorf("rule %s's pattern %q: %v", rule.name, pattern, err)
			}
		}
	}
}
