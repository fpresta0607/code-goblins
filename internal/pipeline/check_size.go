package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Size is how deep a gate run checks a change, the lightest first.
type Size int

const (
	// Light checks a change on a smaller model than its task's: one of
	// documentation, tests or a small change of code.
	Light Size = iota + 1
	// Full checks a change on the models its task's lanes name.
	Full
	// Strongest checks a change on its harness's strongest model, as a change
	// that touches credentials, merging, money or production is, however
	// small it is.
	Strongest
)

func (s Size) String() string {
	switch s {
	case Light:
		return "light"
	case Full:
		return "full"
	case Strongest:
		return "strongest"
	}
	return "unsized"
}

// SmallChangeLines is the most lines of code, besides documentation and
// tests, a change sized light by its size changes.
const SmallChangeLines = 50

// CheckSize is a change's Size, the rule that chose it and why.
type CheckSize struct {
	Size Size
	Rule string
	Why  string
}

type pathRule struct {
	name  string
	paths []string
}

// riskRules are the paths whose change keeps a gate run's checks on the
// strongest model however small it is, by rule, as matchesPath reads them. A
// path matched in error only costs depth, and a project's record adds paths
// of its own.
var riskRules = []pathRule{
	{"credentials", []string{"*auth*", "*credential*", "*secret*", "*token*", "*vault*", "*password*", "*login*", ".env*", "*.pem", "*.key"}},
	{"merging", []string{"*merge*", "*landing*"}},
	{"money", []string{"*payment*", "*billing*", "*invoice*", "*stripe*", "*price*", "*pricing*", "*budget*", "*spend*", "*cost*"}},
	{"production", []string{"*deploy*", "*release*", "*production*", "prod", "*infra*", "*terraform*", "*.tf", "dockerfile*", "*compose*.y*ml", ".github/workflows/", "*migration*", "*migrate*"}},
}

// SizeChecks sizes a gate run's checks by the files a branch changes, as
// BranchSizeOf counts them, under riskRules and the project's own paths by
// rule name. A change that touches a path of a rule, before or after a
// rename, and in a file the size leaves out too, is Strongest. Otherwise a
// change of documentation, tests or both alone is Light, and so is one that
// changes at most SmallChangeLines of code besides them, while a larger one,
// or one with no file counted, is Full.
func SizeChecks(changes BranchSize, projectPaths map[string][]string) CheckSize {
	for _, uncounted := range changes.Uncounted {
		if rule, pattern, ok := riskOf(uncounted, projectPaths); ok {
			return CheckSize{Size: Strongest, Rule: rule, Why: fmt.Sprintf("it changes %s, which %s matches", uncounted, pattern)}
		}
	}
	var docs, tests, code, codeLines int
	for _, file := range changes.Files {
		for _, changed := range []string{file.Path, file.OldPath} {
			if changed == "" {
				continue
			}
			if rule, pattern, ok := riskOf(changed, projectPaths); ok {
				return CheckSize{Size: Strongest, Rule: rule, Why: fmt.Sprintf("it changes %s, which %s matches", changed, pattern)}
			}
		}
		switch {
		case isDocumentation(file.Path):
			docs++
		case isTest(file.Path):
			tests++
		default:
			code++
			codeLines += file.Lines
		}
	}
	switch {
	case len(changes.Files) == 0:
		return CheckSize{Size: Full, Rule: "unsized", Why: "it changes no file a branch's size counts"}
	case code == 0 && tests == 0:
		return CheckSize{Size: Light, Rule: "docs", Why: "it changes documentation alone"}
	case code == 0 && docs == 0:
		return CheckSize{Size: Light, Rule: "tests", Why: "it changes tests alone"}
	case code == 0:
		return CheckSize{Size: Light, Rule: "docs-and-tests", Why: "it changes documentation and tests alone"}
	case codeLines <= SmallChangeLines:
		return CheckSize{Size: Light, Rule: "small", Why: fmt.Sprintf("it changes %d lines of code besides documentation and tests, at most %d", codeLines, SmallChangeLines)}
	}
	return CheckSize{Size: Full, Rule: "larger", Why: fmt.Sprintf("it changes %d lines of code besides documentation and tests, over the %d of a small change", codeLines, SmallChangeLines)}
}

// riskOf is the rule whose path file matches, riskRules before the project's
// own, and the pattern that matched.
func riskOf(file string, projectPaths map[string][]string) (rule, pattern string, ok bool) {
	for _, risk := range riskRules {
		for _, pattern := range risk.paths {
			if matchesPath(pattern, file) {
				return risk.name, pattern, true
			}
		}
	}
	for _, rule := range slices.Sorted(maps.Keys(projectPaths)) {
		for _, pattern := range projectPaths[rule] {
			if matchesPath(pattern, file) {
				return rule, pattern, true
			}
		}
	}
	return "", "", false
}

// matchesPath reports whether pattern matches file, a slash path from the
// repository's top, as path.Match reads it and ignoring case. As a .gitignore
// line does, a pattern with no slash, or with only a trailing one, matches a
// file or folder name at any depth, and any other matches from the top the
// file or a folder that holds it.
func matchesPath(pattern, file string) bool {
	pattern = strings.ToLower(strings.TrimSuffix(pattern, "/"))
	names := strings.Split(strings.ToLower(file), "/")
	if !strings.Contains(pattern, "/") {
		return slices.ContainsFunc(names, func(name string) bool {
			matched, _ := path.Match(pattern, name)
			return matched
		})
	}
	pattern = strings.TrimPrefix(pattern, "/")
	for end := 1; end <= len(names); end++ {
		if matched, _ := path.Match(pattern, strings.Join(names[:end], "/")); matched {
			return true
		}
	}
	return false
}

func isDocumentation(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".md", ".mdx", ".markdown", ".rst", ".adoc":
		return true
	}
	return strings.HasPrefix(strings.ToLower(file), "docs/")
}

// isTest reports a test file by the names test runners find tests by, or one
// in a folder that holds tests or their data.
func isTest(file string) bool {
	name := strings.ToLower(path.Base(file))
	stem := strings.TrimSuffix(name, path.Ext(name))
	if strings.HasPrefix(stem, "test_") && path.Ext(name) == ".py" || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, "_spec") {
		return true
	}
	return slices.ContainsFunc(strings.Split(strings.ToLower(path.Dir(file)), "/"), func(folder string) bool {
		return folder == "testdata" || folder == "tests" || folder == "__tests__"
	})
}

// ReviewErrorRun is the latest run of branch in project whose review found an
// error-severity problem in any of its rounds, or "" when none did. A round
// that names an error but cannot be read counts as one, so a round written in
// another form costs a light change depth and never blocks its start.
func (r Reader) ReviewErrorRun(ctx context.Context, project, branch string) (string, error) {
	var rounds []struct {
		RunID    string `json:"run_id"`
		Findings string `json:"review_findings"`
	}
	query := `SELECT runs.id AS run_id, q.findings_json AS review_findings FROM runs JOIN repos ON repos.id=runs.repo_id JOIN step_results s ON s.run_id=runs.id AND s.step_name='review' JOIN step_rounds q ON q.step_result_id=s.id WHERE lower(replace(repos.working_path,char(92),'/'))=lower(` + sqlString(filepath.ToSlash(project)) + `) AND runs.branch=` + sqlString(branch) + ` AND q.findings_json LIKE '%"error"%' ORDER BY runs.created_at DESC, runs.id DESC`
	if err := r.query(ctx, query, &rounds); err != nil {
		return "", err
	}
	for _, round := range rounds {
		var report struct {
			Findings []finding `json:"findings"`
		}
		if json.Unmarshal([]byte(round.Findings), &report) != nil || slices.ContainsFunc(report.Findings, func(f finding) bool { return f.Severity == "error" }) {
			return round.RunID, nil
		}
	}
	return "", nil
}
