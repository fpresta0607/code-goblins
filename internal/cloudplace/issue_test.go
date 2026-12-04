package cloudplace

import "testing"

// The issue a brief claims is the first address of an issue of the task's
// own repository it holds; one of another repository, or a pull request, is
// not its ask.
func TestTheIssueABriefClaimsIsItsRepositorysFirstIssueAddress(t *testing.T) {
	for name, c := range map[string]struct {
		brief string
		want  string
	}{
		"one issue":            {"Build it, as https://github.com/owner/demo/issues/12 says.", "https://github.com/owner/demo/issues/12"},
		"the first of two":     {"https://github.com/owner/demo/issues/12 then https://github.com/owner/demo/issues/13", "https://github.com/owner/demo/issues/12"},
		"another repository's": {"See https://github.com/owner/other/issues/4.", ""},
		"a pull request":       {"See https://github.com/owner/demo/pull/9.", ""},
		"none":                 {"Build it.", ""},
		"a longer name":        {"See https://github.com/owner/demo-two/issues/5.", ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			got := IssueIn(c.brief, "owner/demo")

			// Assert
			if got != c.want {
				t.Errorf("IssueIn = %q, want %q", got, c.want)
			}
		})
	}
}
