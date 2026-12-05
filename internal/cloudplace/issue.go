package cloudplace

import (
	"regexp"
	"strings"
)

// issueAddress is the address of a GitHub issue, with its repository and number.
var issueAddress = regexp.MustCompile(`https://github\.com/([A-Za-z0-9-]+/[A-Za-z0-9_.-]+)/issues/([0-9]+)`)

// IssueIn is the address of the first issue of repository, "owner/name",
// that brief names, the ask a cloud place is sent, or "" for none.
func IssueIn(brief, repository string) string {
	for _, match := range issueAddress.FindAllStringSubmatch(brief, -1) {
		if strings.EqualFold(match[1], repository) {
			return match[0]
		}
	}
	return ""
}
