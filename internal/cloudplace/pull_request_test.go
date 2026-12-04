package cloudplace

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

const pullsPath = "repos/owner/demo/pulls?state=all&sort=updated&direction=desc&per_page=100"

// checksPath is where GitHub lists the check runs of the commit sha.
func checksPath(sha string) string {
	return "repos/owner/demo/commits/" + sha + "/check-runs?per_page=100"
}

// statusPath is where GitHub gives the combined commit status of sha.
func statusPath(sha string) string {
	return "repos/owner/demo/commits/" + sha + "/status"
}

// A task's marker is the line its pull request holds.
func TestAMarkerNamesItsTask(t *testing.T) {
	// Act
	marker := Marker("task-a")

	// Assert
	if want := "<!-- goblins-task task-a -->"; marker != want {
		t.Errorf("Marker = %q, want %q", marker, want)
	}
}

// The pull request holding a task's marker is found among the others, with
// the branch and head it is at and whether it is open.
func TestTheMarkedPullRequestIsFoundAmongOthers(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[
			{"html_url":"https://github.com/owner/demo/pull/3","body":"unrelated","state":"open","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"feature","sha":"aaa"}},
			{"html_url":"https://github.com/owner/demo/pull/9","body":"Part of #7\n\n<!-- goblins-task task-a -->","state":"open","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}
		]`,
		checksPath("bbb"): `{"check_runs":[{"conclusion":"success"},{"conclusion":null}]}`,
		statusPath("bbb"): `{"state":"success"}`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	want := PullRequest{URL: "https://github.com/owner/demo/pull/9", Branch: "goblins/task-a", Head: "bbb", IsOpen: true}
	if err != nil || found == nil || *found != want {
		t.Errorf("FindPullRequest = %+v, %v; want %+v", found, err, want)
	}
}

// A pull request from a fork never stands for a task, whatever its body
// says, since every cloud place pushes its branch to the repository itself:
// anyone may open one in a public repository with a task's marker in it.
func TestAMarkedPullRequestFromAForkIsNotTheTasks(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"open","head":{"repo":{"full_name":"stranger/demo"},"ref":"goblins/task-a","sha":"bbb"}}]`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	if err != nil || found != nil {
		t.Errorf("FindPullRequest = %+v, %v; want none from a fork", found, err)
	}
}

// A task named a is not tied to the pull request of the task named ab.
func TestAPullRequestMarkedForALongerTaskNameIsNotFound(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task ab -->","state":"open","head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/ab","sha":"bbb"}}]`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "a", "")

	// Assert
	if err != nil || found != nil {
		t.Errorf("FindPullRequest = %+v, %v; want none", found, err)
	}
}

// A task with no marked pull request has none, which is not an error.
func TestATaskWithNoMarkedPullRequestHasNone(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[{"html_url":"https://github.com/owner/demo/pull/3","body":null,"state":"open","head":{"repo":{"full_name":"owner/demo"},"ref":"feature","sha":"aaa"}}]`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	if err != nil || found != nil {
		t.Errorf("FindPullRequest = %+v, %v; want none", found, err)
	}
}

// A merged pull request is closed with a merge time, and its checks are no
// longer read, since nothing judges it any more.
func TestAMergedPullRequestIsReadWithoutItsChecks(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"closed","merged_at":"2026-12-04T11:00:00Z","head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}]`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	want := PullRequest{URL: "https://github.com/owner/demo/pull/9", Branch: "goblins/task-a", Head: "bbb", IsMerged: true}
	if err != nil || found == nil || *found != want {
		t.Errorf("FindPullRequest = %+v, %v; want %+v", found, err, want)
	}
}

// A pull request closed with no merge is neither open nor merged.
func TestAClosedUnmergedPullRequestIsNeitherOpenNorMerged(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"closed","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}]`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	want := PullRequest{URL: "https://github.com/owner/demo/pull/9", Branch: "goblins/task-a", Head: "bbb"}
	if err != nil || found == nil || *found != want {
		t.Errorf("FindPullRequest = %+v, %v; want %+v", found, err, want)
	}
}

// An open pull request has failed checks when any of its check runs ended in
// failure, a timeout or a start that failed, and not for any other end.
func TestAnOpenPullRequestHasFailedChecksOnlyForAFailingConclusion(t *testing.T) {
	for name, c := range map[string]struct {
		checks string
		want   bool
	}{
		"all succeeded":       {`{"check_runs":[{"conclusion":"success"},{"conclusion":"skipped"}]}`, false},
		"still running":       {`{"check_runs":[{"conclusion":null},{"conclusion":"success"}]}`, false},
		"cancelled":           {`{"check_runs":[{"conclusion":"cancelled"}]}`, false},
		"no check runs":       {`{"check_runs":[]}`, false},
		"one failure":         {`{"check_runs":[{"conclusion":"success"},{"conclusion":"failure"}]}`, true},
		"one timeout":         {`{"check_runs":[{"conclusion":"timed_out"}]}`, true},
		"one startup failure": {`{"check_runs":[{"conclusion":"startup_failure"}]}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			client := github(map[string]string{
				pullsPath:         `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"open","head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}]`,
				checksPath("bbb"): c.checks,
				statusPath("bbb"): `{"state":"success"}`,
			})

			// Act
			found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

			// Assert
			if err != nil || found == nil || found.HasFailedChecks != c.want {
				t.Errorf("FindPullRequest = %+v, %v; want HasFailedChecks %v", found, err, c.want)
			}
		})
	}
}

// What GitHub cannot answer is an error that says what was being read, never
// a task with no pull request.
func TestAFailedReadOfPullRequestsIsAnError(t *testing.T) {
	for name, c := range map[string]struct {
		answers map[string]string
		reading string
	}{
		"the list": {nil, "pull requests"},
		"the checks": {
			map[string]string{pullsPath: `[{"html_url":"u","body":"<!-- goblins-task task-a -->","state":"open","head":{"repo":{"full_name":"owner/demo"},"ref":"b","sha":"bbb"}}]`},
			"check runs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			client := githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if body, isThere := c.answers[strings.TrimPrefix(r.URL.RequestURI(), "/")]; isThere {
					w.Write([]byte(body))
					return
				}
				http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
			}))

			// Act
			found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

			// Assert
			if err == nil || found != nil || githubapi.StatusOf(err) != http.StatusInternalServerError || !strings.Contains(err.Error(), c.reading) {
				t.Errorf("FindPullRequest = %+v, %v; want GitHub's 500 while reading %s", found, err, c.reading)
			}
		})
	}
}

// Once a task's pull request is known it is read by its number, so it is
// still found after more than a page of other pull requests moved past it.
func TestAKnownPullRequestIsReadByItsNumber(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath:                  `[]`,
		"repos/owner/demo/pulls/9": `{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"closed","merged_at":"2026-12-04T12:00:00Z","head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "https://github.com/owner/demo/pull/9")

	// Assert
	if err != nil || found == nil || !found.IsMerged || found.Head != "bbb" {
		t.Errorf("FindPullRequest = %+v, %v; want the merged pull request 9", found, err)
	}
}

// An open marked pull request is the task's over a closed one updated since,
// so a comment on an old closed attempt never fails a task.
func TestAnOpenMarkedPullRequestWinsOverAClosedOne(t *testing.T) {
	// Arrange
	client := github(map[string]string{
		pullsPath: `[
			{"html_url":"https://github.com/owner/demo/pull/8","body":"<!-- goblins-task task-a -->","state":"closed","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"aaa"}},
			{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"open","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}
		]`,
		checksPath("bbb"): `{"check_runs":[]}`,
		statusPath("bbb"): `{"state":"success"}`,
	})

	// Act
	found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

	// Assert
	if err != nil || found == nil || found.URL != "https://github.com/owner/demo/pull/9" || !found.IsOpen {
		t.Errorf("FindPullRequest = %+v, %v; want the open pull request 9", found, err)
	}
}

// A check that reports through a commit status, not a check run, counts
// when it fails.
func TestAFailedCommitStatusIsAFailedCheck(t *testing.T) {
	for state, want := range map[string]bool{"failure": true, "error": true, "pending": false, "success": false} {
		t.Run(state, func(t *testing.T) {
			// Arrange
			client := github(map[string]string{
				pullsPath:         `[{"html_url":"https://github.com/owner/demo/pull/9","body":"<!-- goblins-task task-a -->","state":"open","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"goblins/task-a","sha":"bbb"}}]`,
				checksPath("bbb"): `{"check_runs":[{"conclusion":"success"}]}`,
				statusPath("bbb"): `{"state":"` + state + `"}`,
			})

			// Act
			found, err := FindPullRequest(context.Background(), client, "owner/demo", "task-a", "")

			// Assert
			if err != nil || found == nil || found.HasFailedChecks != want {
				t.Errorf("FindPullRequest = %+v, %v; want failed checks %v", found, err, want)
			}
		})
	}
}
