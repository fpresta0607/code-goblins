package shipped

import (
	"context"
	"net/http"
	"regexp"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/release"
)

var (
	// releaseVersion is a version a release names, v0.5.23 as the release
	// build stamps it or 0.5.23 without the v, whose tag is v0.5.23.
	releaseVersion = regexp.MustCompile(`^v?(\d+\.\d+\.\d+(?:[-+].+)?)$`)
	// buildCommit is the commit a build made from a clone names, as in
	// main-2d22bd69 and main-2d22bd69-dirty.
	buildCommit = regexp.MustCompile(`-([0-9a-f]{7,40})(-dirty)?$`)
)

// InstalledHolds says whether the running build, named by version, holds
// commit of Code Goblins' own repository. A build that names neither a release
// nor a commit, such as a dev build, holds nothing, and neither does one
// GitHub does not know.
func InstalledHolds(ctx context.Context, github Getter, commit, version string) (bool, error) {
	var ref string
	if released := releaseVersion.FindStringSubmatch(version); released != nil {
		ref = "v" + released[1]
	} else if built := buildCommit.FindStringSubmatch(version); built != nil {
		ref = built[1]
	} else {
		return false, nil
	}
	isAhead, err := holds(ctx, github, release.Repository, commit, ref)
	if githubapi.StatusOf(err) == http.StatusNotFound {
		return false, nil
	}
	return isAhead, err
}
