package shipped

import "testing"

func TestPlainLine(t *testing.T) {
	for _, test := range []struct {
		name       string
		title      string
		body       string
		wantLine   string
		wantBehind bool
	}{
		{"the For you line is the line", "feat(board): add a key row", "## Summary\nstuff\n\n## For you\nOn a phone each terminal has a row of keys.\n", "On a phone each terminal has a row of keys.", false},
		{"any heading level and case names it", "feat: x", "### FOR YOU\n\nThe window opens inside your screen.", "The window opens inside your screen.", false},
		{"a list marker is taken off", "feat: x", "## For you\n- Chat shows its mode.\n- second", "Chat shows its mode.", false},
		{"a star marker is taken off", "feat: x", "## For you\n* Chat shows its mode.", "Chat shows its mode.", false},
		{"blank lines after the heading are skipped", "feat: x", "## For you\r\n\r\n  Copied shows centered.  \r\n", "Copied shows centered.", false},
		{"a For you heading with nothing under it falls back to the title", "fix(ui): center the copied pill", "## For you\n", "Center the copied pill", false},
		{"the next heading ends an empty For you", "fix(ui): center the copied pill", "## For you\n## Test plan\nran it", "Center the copied pill", false},
		{"no For you heading falls back to the title", "fix(ui): center the copied pill (#3343)", "## Summary\nstuff", "Center the copied pill", false},
		{"a title with no type is kept and capitalized", "open the window inside its work area", "", "Open the window inside its work area", false},
		{"a breaking type with a scope is cleaned", "feat(api)!: drop the old route", "", "Drop the old route", false},
		{"a For you line of a docs change is still flagged behind", "docs: describe the card", "## For you\nNothing changes, this is only a doc.", "Nothing changes, this is only a doc.", true},
		{"build is behind", "build(deps): bump x", "", "Bump x", true},
		{"chore is behind", "chore: tidy", "", "Tidy", true},
		{"ci is behind", "ci: faster checks", "", "Faster checks", true},
		{"refactor is behind", "refactor(supervisor): split a file", "", "Split a file", true},
		{"style is behind", "style: format", "", "Format", true},
		{"test is behind", "test(train): pin a case", "", "Pin a case", true},
		{"fix is not behind", "fix: crash", "", "Crash", false},
		{"perf is not behind", "perf: faster board", "", "Faster board", false},
		{"a type in capitals is read", "DOCS: words", "", "Words", true},
		{"an empty everything is empty", "", "", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			line, isBehind := PlainLine(test.title, test.body)

			// Assert
			if line != test.wantLine || isBehind != test.wantBehind {
				t.Errorf("PlainLine(%q, %q) = (%q, %t), want (%q, %t)", test.title, test.body, line, isBehind, test.wantLine, test.wantBehind)
			}
		})
	}
}

func TestProjectName(t *testing.T) {
	for _, test := range []struct{ repository, want string }{
		{"fpresta0607/code-goblins", "Code Goblins"},
		{"fpresta0607/PrecisionDocs-AI", "PrecisionDocs AI"},
		{"o/ap-flow", "Ap Flow"},
		{"o/no-mistakes", "No Mistakes"},
		{"o/russo-pool-spa", "Russo Pool Spa"},
		{"o/SIQshift", "SIQshift"},
		{"o/app", "App"},
		{"code-goblins", "Code Goblins"},
		{"o/v2-site", "V2 Site"},
	} {
		t.Run(test.repository, func(t *testing.T) {
			if got := ProjectName(test.repository); got != test.want {
				t.Errorf("ProjectName(%q) = %q, want %q", test.repository, got, test.want)
			}
		})
	}
}
