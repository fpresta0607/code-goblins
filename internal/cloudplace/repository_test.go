package cloudplace

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

// github answers each path it holds with its body, and every other path with
// 404, as GitHub answers a branch with no rules, a file or a secret not there.
func github(answers map[string]string) *githubapi.Client {
	return githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, isThere := answers[strings.TrimPrefix(r.URL.RequestURI(), "/")]
		if !isThere {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		w.Write([]byte(body))
	}))
}

// A repository's default branch counts as protected when a ruleset or its
// classic protection requires a pull request, and not otherwise (#3400).
func TestARepositoryIsReadWithItsDefaultBranchsProtection(t *testing.T) {
	for name, c := range map[string]struct {
		answers   map[string]string
		forbidden string
		want      Repository
	}{
		"a public repository whose ruleset requires a pull request": {
			answers: map[string]string{
				"repos/owner/demo":                     `{"private":false,"default_branch":"main"}`,
				"repos/owner/demo/rules/branches/main": `[{"type":"deletion"},{"type":"pull_request"}]`,
			},
			want: Repository{Name: "owner/demo", IsPublic: true, DefaultBranch: "main", IsProtected: true},
		},
		"a private repository whose classic protection requires reviews": {
			answers: map[string]string{
				"repos/owner/demo":                           `{"private":true,"default_branch":"trunk"}`,
				"repos/owner/demo/rules/branches/trunk":      `[]`,
				"repos/owner/demo/branches/trunk/protection": `{"required_pull_request_reviews":{"required_approving_review_count":0}}`,
			},
			want: Repository{Name: "owner/demo", DefaultBranch: "trunk", IsProtected: true},
		},
		"a repository whose default branch takes a push": {
			answers: map[string]string{
				"repos/owner/demo":                     `{"private":false,"default_branch":"main"}`,
				"repos/owner/demo/rules/branches/main": `[{"type":"deletion"}]`,
			},
			want: Repository{Name: "owner/demo", IsPublic: true, DefaultBranch: "main"},
		},
		"classic protection with no pull request required": {
			answers: map[string]string{
				"repos/owner/demo":                          `{"private":false,"default_branch":"main"}`,
				"repos/owner/demo/rules/branches/main":      `[]`,
				"repos/owner/demo/branches/main/protection": `{"required_status_checks":{"strict":true}}`,
			},
			want: Repository{Name: "owner/demo", IsPublic: true, DefaultBranch: "main"},
		},
		"classic protection this account may not read": {
			answers: map[string]string{
				"repos/owner/demo":                     `{"private":true,"default_branch":"main"}`,
				"repos/owner/demo/rules/branches/main": `[]`,
			},
			forbidden: "repos/owner/demo/branches/main/protection",
			want:      Repository{Name: "owner/demo", DefaultBranch: "main"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			client := github(c.answers)
			if c.forbidden != "" {
				client = githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					path := strings.TrimPrefix(r.URL.RequestURI(), "/")
					if body, isThere := c.answers[path]; isThere {
						w.Write([]byte(body))
						return
					}
					http.Error(w, `{"message":"Must have admin rights to Repository."}`, http.StatusForbidden)
				}))
			}

			// Act
			repository, err := ReadRepository(context.Background(), client, "owner/demo")

			// Assert
			if err != nil || repository != c.want {
				t.Errorf("ReadRepository = %+v, %v; want %+v", repository, err, c.want)
			}
		})
	}
}

// A repository GitHub does not answer for is an error, never a guess.
func TestARepositoryThatCannotBeReadIsAnError(t *testing.T) {
	// Act
	_, err := ReadRepository(context.Background(), github(nil), "owner/demo")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("ReadRepository = %v, want GitHub's refusal", err)
	}
}

// A runner takes a public repository's task only once its workflow is on the
// default branch and its Claude sign-in is a repository secret.
func TestARunnerHasRoomOnlyWithItsWorkflowAndSecret(t *testing.T) {
	const (
		workflow = "repos/owner/demo/contents/.github/workflows/goblins-task.yml?ref=main"
		secret   = "repos/owner/demo/actions/secrets/CLAUDE_CODE_OAUTH_TOKEN"
	)
	for name, c := range map[string]struct {
		answers map[string]string
		isOpen  bool
		want    string
	}{
		"both installed":   {map[string]string{workflow: `{}`, secret: `{}`}, true, "installed"},
		"no workflow":      {map[string]string{secret: `{}`}, false, "workflow .github/workflows/goblins-task.yml is not on main"},
		"no secret":        {map[string]string{workflow: `{}`}, false, "secret CLAUDE_CODE_OAUTH_TOKEN is not set"},
		"nothing answered": {nil, false, "not on main"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			repository := Repository{Name: "owner/demo", IsPublic: true, DefaultBranch: "main", IsProtected: true}

			// Act
			room := RunnerRoom(context.Background(), github(c.answers), repository)

			// Assert
			if room.IsOpen != c.isOpen || !strings.Contains(room.Why, c.want) {
				t.Errorf("RunnerRoom = %+v, want open %v saying %q", room, c.isOpen, c.want)
			}
		})
	}
}
