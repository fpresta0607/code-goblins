package pipeline

import (
	"context"
	"database/sql"
	"path"
	"path/filepath"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatedb"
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
		{"documentation only", changed(ChangedFile{Path: "README.md", Lines: 40}, ChangedFile{Path: "docs/pipeline/guide.html", Lines: 300}), nil, Light, "docs"},
		{"tests only", changed(ChangedFile{Path: "internal/spawn/spawn_test.go", Lines: 400}, ChangedFile{Path: "frontend/src/board.test.tsx", Lines: 90}, ChangedFile{Path: "tests/test_cli.py", Lines: 12}, ChangedFile{Path: "internal/gatetest/testdata/plan.json", Lines: 30}), nil, Light, "tests"},
		{"documentation and tests", changed(ChangedFile{Path: "docs/pipeline.md", Lines: 20}, ChangedFile{Path: "internal/spawn/spawn_test.go", Lines: 40}), nil, Light, "docs-and-tests"},
		{"a small change of code with its tests and documentation", changed(ChangedFile{Path: "internal/spawn/spawn_test.go", Lines: 600}, ChangedFile{Path: "internal/spawn/spawn.go", Lines: 30}, ChangedFile{Path: "docs/spawn.md", Lines: 20}, ChangedFile{Path: "config/verify.json", Lines: 2}), nil, Light, "small"},
		{"code at the small limit", changed(ChangedFile{Path: "internal/spawn/spawn.go", Lines: SmallChangeLines}), nil, Light, "small"},
		{"code past the small limit", changed(ChangedFile{Path: "internal/spawn/spawn.go", Lines: SmallChangeLines - 10}, ChangedFile{Path: "internal/fleet/queued.go", Lines: 11}), nil, Full, "larger"},
		{"documentation with a larger change of code takes the larger size", changed(ChangedFile{Path: "docs/spawn.md", Lines: 5}, ChangedFile{Path: "internal/spawn/spawn.go", Lines: 200}), nil, Full, "larger"},
		{"a Go file named test_ is code", changed(ChangedFile{Path: "internal/server/test_fixtures.go", Lines: 400}), nil, Full, "larger"},
		{"a Python file named test_ is a test", changed(ChangedFile{Path: "scripts/test_cli.py", Lines: 400}), nil, Light, "tests"},
		{"a dependency list is code", changed(ChangedFile{Path: "requirements.txt", Lines: 300}), nil, Full, "larger"},
		{"a build file is code", changed(ChangedFile{Path: "internal/spawn/spawn.go", Lines: 40}, ChangedFile{Path: "CMakeLists.txt", Lines: 200}), nil, Full, "larger"},
		{"credentials, one line", changed(ChangedFile{Path: "internal/auth/vault.go", Lines: 1}), nil, Strongest, "credentials"},
		{"a test of credentials", changed(ChangedFile{Path: "internal/browserlogin/login_test.go", Lines: 3}), nil, Strongest, "credentials"},
		{"merging", changed(ChangedFile{Path: "internal/landing/batch.go", Lines: 2}), nil, Strongest, "merging"},
		{"money", changed(ChangedFile{Path: "internal/usage/billing.go", Lines: 2}), nil, Strongest, "money"},
		{"production by its workflows", changed(ChangedFile{Path: ".github/workflows/ci.yml", Lines: 1}), nil, Strongest, "production"},
		{"production by its image", changed(ChangedFile{Path: "Dockerfile", Lines: 1}), nil, Strongest, "production"},
		{"documentation with production takes the larger size", changed(ChangedFile{Path: "docs/spawn.md", Lines: 300}, ChangedFile{Path: "scripts/deploy.ps1", Lines: 1}), nil, Strongest, "production"},
		{"a name of another case", changed(ChangedFile{Path: "Internal/OAuth/Client.go", Lines: 1}), nil, Strongest, "credentials"},
		{"a project's own production path", changed(ChangedFile{Path: "services/api/main.go", Lines: 4}), map[string][]string{"production": {"services/api/"}}, Strongest, "production"},
		{"a project's own rule", changed(ChangedFile{Path: "db/schema/0042_users.sql", Lines: 4}), map[string][]string{"schema": {"*.sql"}}, Strongest, "schema"},
		{"a project's path anchored at the top", changed(ChangedFile{Path: "internal/ops/run.go", Lines: 4}), map[string][]string{"production": {"/ops"}}, Light, "small"},
		{"a project's path anchored at the top, matched", changed(ChangedFile{Path: "ops/run.go", Lines: 4}), map[string][]string{"production": {"/ops"}}, Strongest, "production"},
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

// A rename that moves a file out of a path a rule names is sized by the path
// it left as well as the one it took, as git diff --numstat -z writes a
// rename: an empty path, then the old path and the new.
func TestSizeChecksSizesARenameByItsOldPathToo(t *testing.T) {
	for _, test := range []struct{ name, numstat, wantRule string }{
		{"out of the workflows folder", "0\t0\t\x00.github/workflows/ci.yml\x00.github/ci.yml.disabled\x00", "production"},
		{"out of an auth folder", "20\t10\t\x00internal/auth/session.go\x00internal/session/session.go\x00", "credentials"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			changes, err := numstatSize(test.numstat)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			got := SizeChecks(changes, nil)

			// Assert
			if got.Size != Strongest || got.Rule != test.wantRule {
				t.Errorf("SizeChecks(%+v) = %+v, want strongest by rule %s", changes, got, test.wantRule)
			}
		})
	}
}

// A risk path is read in the files a branch's size leaves out as well: a
// binary file, a file the default branch marks generated, a lock file and the
// old path of a file renamed out of a generated one each keep a change beside
// documentation on the strongest model.
func TestSizeChecksReadsRiskPathsInFilesTheSizeLeavesOut(t *testing.T) {
	for _, test := range []struct {
		name, file, text, renamedFrom string
		want                          Size
		wantRule                      string
	}{
		{"documentation alone", "", "", "", Light, "docs"},
		{"a binary file", "deploy/certs/prod.pfx", "\x00\x01\x02binary", "", Strongest, "production"},
		{"a file marked generated", ".github/workflows/triage.lock.yml", lines(80), "", Strongest, "production"},
		{"a lock file", "deploy/package-lock.json", lines(40), "", Strongest, "production"},
		{"a file renamed out of a generated one", "config/triage.yml", lines(80), ".github/workflows/triage.lock.yml", Strongest, "production"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			repo, git, write := gitRepository(t)
			git("init", "-q", "-b", "main")
			write(".gitattributes", ".github/workflows/*.lock.yml linguist-generated=true\n")
			write("README.md", lines(1))
			if test.renamedFrom != "" {
				write(test.renamedFrom, test.text)
			}
			git("add", "-A")
			git("commit", "-q", "-m", "base")
			main := git("rev-parse", "HEAD")
			git("checkout", "-q", "-b", "feature")
			write("README.md", lines(3))
			switch {
			case test.renamedFrom != "":
				write(test.file, test.text)
				git("rm", "-q", test.renamedFrom)
			case test.file != "":
				write(test.file, test.text)
			}
			git("add", "-A")
			git("commit", "-q", "-m", "feature")
			changes, err := BranchSizeOf(context.Background(), execx.OSRunner{}, repo, main)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			got := SizeChecks(changes, nil)

			// Assert
			if got.Size != test.want || got.Rule != test.wantRule {
				t.Errorf("SizeChecks(%+v) = %+v, want %s by rule %s", changes, got, test.want, test.wantRule)
			}
		})
	}
}

// The latest run with an error-severity review finding is read from the
// gate's own record of each review round: the newest such run of the asked
// project's branch, past a newer review of warnings alone and a newer error
// another step found, and never a run of another branch or project. A round
// that names an error but cannot be read counts as one.
func TestReviewErrorRunIsTheNewestRunOfTheBranchWhoseReviewFoundAnError(t *testing.T) {
	// Arrange
	root := t.TempDir()
	project := filepath.Join(root, "project")
	writer, err := sql.Open("sqlite", filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.Exec(`
CREATE TABLE repos(id TEXT, working_path TEXT);
CREATE TABLE runs(id TEXT, repo_id TEXT, branch TEXT, created_at INTEGER);
CREATE TABLE step_results(id TEXT, run_id TEXT, step_name TEXT);
CREATE TABLE step_rounds(id TEXT, step_result_id TEXT, findings_json TEXT);
INSERT INTO repos VALUES ('repo', ?), ('other-repo', ?);
INSERT INTO runs VALUES ('older-error', 'repo', 'feat/x', 100), ('newer-error', 'repo', 'feat/x', 200), ('warnings', 'repo', 'feat/x', 300), ('test-error', 'repo', 'feat/x', 400), ('other-branch', 'repo', 'feat/y', 500), ('other-repo', 'other-repo', 'feat/x', 600), ('unreadable', 'repo', 'feat/u', 700);
INSERT INTO step_results VALUES ('s1', 'older-error', 'review'), ('s2', 'newer-error', 'review'), ('s3', 'warnings', 'review'), ('s4', 'test-error', 'test'), ('s5', 'other-branch', 'review'), ('s6', 'other-repo', 'review'), ('s7', 'unreadable', 'review');
INSERT INTO step_rounds VALUES
 ('q1', 's1', '{"findings":[{"id":"a","severity":"error"}]}'),
 ('q2', 's2', '{"findings":[{"id":"b","severity":"warning"}]}'),
 ('q3', 's2', '{"findings":[{"id":"c","severity":"error"}]}'),
 ('q4', 's3', '{"findings":[{"id":"d","severity":"warning","description":"error"}]}'),
 ('q5', 's4', '{"findings":[{"id":"e","severity":"error"}]}'),
 ('q6', 's5', '{"findings":[{"id":"f","severity":"error"}]}'),
 ('q7', 's6', '{"findings":[{"id":"g","severity":"error"}]}'),
 ('q8', 's7', '{"findings":[{"id":"h","severity":"error"');
`, project, filepath.Join(root, "other"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader := Reader{Root: root, Commands: gatedb.Runner{Next: execx.OSRunner{}}}

	// Act
	run, err := reader.ReviewErrorRun(context.Background(), project, "feat/x")
	none, noneErr := reader.ReviewErrorRun(context.Background(), project, "feat/z")
	unreadable, unreadableErr := reader.ReviewErrorRun(context.Background(), project, "feat/u")

	// Assert
	if err != nil || run != "newer-error" {
		t.Errorf("ReviewErrorRun(feat/x) = %q, %v; want newer-error", run, err)
	}
	if unreadableErr != nil || unreadable != "unreadable" {
		t.Errorf("ReviewErrorRun(feat/u) = %q, %v; want unreadable", unreadable, unreadableErr)
	}
	if noneErr != nil || none != "" {
		t.Errorf("ReviewErrorRun(feat/z) = %q, %v; want none", none, noneErr)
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
