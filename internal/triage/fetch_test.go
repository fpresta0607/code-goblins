package triage

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

func pullNodeAnswer(number int, title, mergedAt string, isMerged bool, repository string) map[string]any {
	return map[string]any{
		"number": number, "title": title, "body": "body of " + title, "merged": isMerged, "mergedAt": mergedAt,
		"repository": map[string]string{"nameWithOwner": repository},
		"files":      map[string]any{"nodes": []map[string]string{{"path": "list.go"}}},
	}
}

// issueGitHub answers the issue query with the issue and its pull requests,
// or with GitHub's NOT_FOUND when there is none, and the search with found,
// keeping each search's query in searched.
func issueGitHub(t *testing.T, issue map[string]any, found []map[string]any, searched *[]string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		query, variables, err := githubtest.Query(request)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(query, "search(") {
			*searched = append(*searched, variables["q"].(string))
			githubtest.Answer(w, map[string]any{"search": map[string]any{"nodes": found}})
			return
		}
		if issue == nil {
			githubtest.Write(w, http.StatusOK, map[string]any{
				"data":   map[string]any{"repository": map[string]any{"issue": nil}},
				"errors": []map[string]any{{"type": "NOT_FOUND", "path": []string{"repository", "issue"}, "message": fmt.Sprintf("Could not resolve to an Issue with the number of %v.", variables["number"])}},
			})
			return
		}
		githubtest.Answer(w, map[string]any{"repository": map[string]any{"issue": issue}})
	})
}

func TestFetchReadsTheIssueItsOwnMergedPullRequestsOldestFirstAndItsOpenNeighbours(t *testing.T) {
	// Arrange
	issue := map[string]any{
		"number": 7, "title": "The list sorts by id", "body": "It should sort by name.", "state": "OPEN",
		"closedByPullRequestsReferences": map[string]any{"nodes": []any{pullNodeAnswer(12, "later fix", "2026-11-30T10:00:00Z", true, "acme/widgets")}},
		"timelineItems": map[string]any{"nodes": []any{
			map[string]any{"source": pullNodeAnswer(9, "first fix", "2026-11-20T10:00:00Z", true, "acme/widgets")},
			map[string]any{"source": pullNodeAnswer(12, "later fix", "2026-11-30T10:00:00Z", true, "acme/widgets")},
			map[string]any{"source": pullNodeAnswer(10, "not merged", "", false, "acme/widgets")},
			map[string]any{"source": pullNodeAnswer(11, "another repository", "2026-11-25T10:00:00Z", true, "acme/gadgets")},
			map[string]any{"source": nil},
		}},
	}
	found := []map[string]any{{"number": 7, "title": "The list sorts by id", "state": "OPEN"}, {"number": 3, "title": "Sort the list by name", "state": "OPEN"}, {}}
	var searched []string
	github := githubtest.Client(issueGitHub(t, issue, found, &searched))

	// Act
	c, err := Fetch(context.Background(), github, "acme/widgets", 7)

	// Assert
	if err != nil || c.Number != 7 || c.Title != "The list sorts by id" || c.Body != "It should sort by name." || c.Repository != "acme/widgets" {
		t.Fatalf("case = %+v, %v; want the issue", c, err)
	}
	if len(c.MergedPullRequests) != 2 || c.MergedPullRequests[0].Number != 9 || c.MergedPullRequests[1].Number != 12 || c.MergedPullRequests[0].Files[0] != "list.go" {
		t.Errorf("pull requests = %+v, want #9 then #12, merged here, once each", c.MergedPullRequests)
	}
	if len(c.SimilarIssues) != 1 || c.SimilarIssues[0].Number != 3 {
		t.Errorf("similar = %+v, want #3 without the issue itself", c.SimilarIssues)
	}
	if len(searched) != 1 || searched[0] != "repo:acme/widgets is:issue is:open list OR sorts" {
		t.Errorf("searched %q, want the open issues sharing the title's longer words", searched)
	}
}

// timelinePage is the page of an issue's timeline a query asks GitHub for:
// its first or its last so many items, oldest first.
var timelinePage = regexp.MustCompile(`timelineItems\((first|last):(\d+)`)

func TestFetchKeepsTheNewestPullRequestsOfALongTimeline(t *testing.T) {
	// Arrange
	var timeline []any
	for number := 1; number <= 150; number++ {
		mergedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(number) * time.Hour).Format(time.RFC3339)
		timeline = append(timeline, map[string]any{"source": pullNodeAnswer(number, "a fix", mergedAt, true, "acme/widgets")})
	}
	github := githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		query, _, err := githubtest.Query(request)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(query, "search(") {
			githubtest.Answer(w, map[string]any{"search": map[string]any{"nodes": []any{}}})
			return
		}
		page := timelinePage.FindStringSubmatch(query)
		if page == nil {
			t.Errorf("query %q asks for no page of the timeline", query)
			return
		}
		count, err := strconv.Atoi(page[2])
		if err != nil {
			t.Error(err)
			return
		}
		count = min(count, len(timeline))
		nodes := timeline[:count]
		if page[1] == "last" {
			nodes = timeline[len(timeline)-count:]
		}
		githubtest.Answer(w, map[string]any{"repository": map[string]any{"issue": map[string]any{
			"number": 7, "title": "The list sorts by id", "body": "It should sort by name.", "state": "OPEN",
			"closedByPullRequestsReferences": map[string]any{"nodes": []any{}},
			"timelineItems":                  map[string]any{"nodes": nodes},
		}}})
	}))

	// Act
	c, err := Fetch(context.Background(), github, "acme/widgets", 7)

	// Assert
	if err != nil || len(c.MergedPullRequests) != 100 || c.MergedPullRequests[0].Number != 51 || c.MergedPullRequests[99].Number != 150 {
		t.Errorf("case = %+v, %v; want the newest 100 pull requests, #51 to #150", c.MergedPullRequests, err)
	}
}

func TestFetchRefusesWhatIsNoIssueItCanRead(t *testing.T) {
	for _, test := range []struct {
		name       string
		repository string
		issue      map[string]any
		wantError  string
	}{
		{name: "no owner", repository: "widgets", wantError: "is not an owner/repository name"},
		{name: "a path", repository: "acme/widgets/extra", wantError: "is not an owner/repository name"},
		{name: "no such issue", repository: "acme/widgets", issue: nil, wantError: "acme/widgets#7 could not be read: GitHub answered Could not resolve to an Issue with the number of 7."},
		{name: "closed", repository: "acme/widgets", issue: map[string]any{"number": 7, "title": "t", "body": "b", "state": "CLOSED"}, wantError: "acme/widgets#7 is closed, and triage reads open issues only"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			var searched []string
			github := githubtest.Client(issueGitHub(t, test.issue, nil, &searched))

			// Act
			_, err := Fetch(context.Background(), github, test.repository, 7)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.wantError) || len(searched) != 0 {
				t.Errorf("err = %v after %d searches, want %q and no search", err, len(searched), test.wantError)
			}
		})
	}
}
