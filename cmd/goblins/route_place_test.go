package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/home"
)

const placeBrief = "Add a dark-mode toggle to the settings page, as https://github.com/owner/demo/issues/12 asks.\n\n## Authentication\n\ncredentials: github\nmcp: none\n\n## Delivery\n\nmode: direct-PR\n"

// placedProject sets the route test's project, a checkout named project, to run where
// runsOn says, with manifest as its project.json, its checkout's origin
// owner/demo, a public repository whose main requires a pull request, and
// GitHub answering with answers beside that.
func placedProject(t *testing.T, h home.Home, deps *commandRuntime, runsOn, manifest string, answers map[string]string) {
	t.Helper()
	if err := (&fleetlink.Board{Dir: linkDir(h)}).SetRunsOn("project", runsOn); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.Data, "projects", "project", "project.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{
		"repos/owner/demo":                     `{"private":false,"default_branch":"main"}`,
		"repos/owner/demo/rules/branches/main": `[{"type":"pull_request"}]`,
	}
	for path, body := range answers {
		all[path] = body
	}
	deps.repositoryOf = func(context.Context, string) (string, error) { return "owner/demo", nil }
	deps.githubAPI = githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, isThere := all[strings.TrimPrefix(r.URL.RequestURI(), "/")]
		if !isThere {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		w.Write([]byte(body))
	}))
}

const plainManifest = `{"project":"project"}`

var runnerReady = map[string]string{
	"repos/owner/demo/contents/.github/workflows/goblins-task.yml?ref=main": `{}`,
	"repos/owner/demo/actions/secrets/CLAUDE_CODE_OAUTH_TOKEN":              `{}`,
}

type placePreview struct {
	Place *struct {
		Place     string `json:"place"`
		Why       string `json:"why"`
		IsWaiting bool   `json:"waiting"`
		NeedError string `json:"need_error"`
	} `json:"place"`
}

func routePlace(t *testing.T, deps commandRuntime, brief string) placePreview {
	t.Helper()
	var stdout, stderr bytes.Buffer
	// A path of this machine's own form, since filepath.Base reads C:\project
	// whole on Linux and the project would be named for all of it.
	checkout := filepath.Join(t.TempDir(), "project")
	exit := runWithRuntime([]string{"route", "--project", checkout, brief}, &stdout, &stderr, deps)
	var preview placePreview
	if exit != 0 || json.Unmarshal(stdout.Bytes(), &preview) != nil {
		t.Fatalf("exit %d, stdout %s, stderr %s", exit, stdout.String(), stderr.String())
	}
	return preview
}

// goblins route names the cloud place it would pick and why, for a project
// set to the cloud places (#3400): a public repository with its runner
// installed goes to the runner, and without it to Claude.
func TestRoutePreviewNamesTheCloudPlaceItWouldPickAndWhy(t *testing.T) {
	for name, c := range map[string]struct {
		answers map[string]string
		want    string
	}{
		"the runner installed":     {runnerReady, fleetlink.GitHubRunner},
		"no runner workflow there": {nil, fleetlink.ClaudeCloud},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h, deps := routedRuntime(t, shippedRoutingJSON(t))
			fixtureQuota(t, &deps, "projected")
			placedProject(t, h, &deps, fleetlink.Cloud, plainManifest, c.answers)

			// Act
			preview := routePlace(t, deps, placeBrief)

			// Assert
			if preview.Place == nil || preview.Place.Place != c.want || preview.Place.IsWaiting || !strings.Contains(preview.Place.Why, "issue #12") {
				t.Errorf("place = %+v, want %s for issue #12", preview.Place, c.want)
			}
		})
	}
}

// The repository a task's code lands in, its checkout's origin, is the one
// whose visibility decides its place, while the issue it claims may sit in
// the project's issue repository: a private codebase never goes to a
// GitHub-hosted runner because its issues are public.
func TestRoutePreviewReadsTheCodesRepositoryAndTheIssuesApart(t *testing.T) {
	// Arrange
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	fixtureQuota(t, &deps, "projected")
	placedProject(t, h, &deps, fleetlink.Cloud, `{"project":"project","issue_repository":"owner/issues"}`, map[string]string{
		"repos/owner/app":                     `{"private":true,"default_branch":"main"}`,
		"repos/owner/app/rules/branches/main": `[{"type":"pull_request"}]`,
	})
	deps.repositoryOf = func(context.Context, string) (string, error) { return "owner/app", nil }
	brief := strings.ReplaceAll(placeBrief, "owner/demo/issues/12", "owner/issues/issues/12")

	// Act
	preview := routePlace(t, deps, brief)

	// Assert
	if preview.Place == nil || preview.Place.Place != fleetlink.ClaudeCloud || !strings.Contains(preview.Place.Why, "private repository; issue #12") {
		t.Errorf("place = %+v, want Claude for the private codebase's issue #12", preview.Place)
	}
}

// The delivery mode the chooser reads is the one spawn would select, from
// the project's posture as well as the brief: a project whose posture is
// local-only keeps a low-risk brief with no mode line on this PC.
func TestRoutePreviewReadsTheModeSpawnWouldSelect(t *testing.T) {
	// Arrange
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	fixtureQuota(t, &deps, "projected")
	placedProject(t, h, &deps, fleetlink.Cloud, `{"project":"project","delivery":{"posture":"local-only"},"verification":{"fast":[["go","test","./..."]]}}`, runnerReady)
	brief := strings.ReplaceAll(placeBrief, "mode: direct-PR\n", "surface: internal\nrisk: low\nreason: a settings toggle\n")

	// Act
	preview := routePlace(t, deps, brief)

	// Assert
	if preview.Place == nil || preview.Place.Place != fleetlink.ThisPC || !strings.Contains(preview.Place.Why, "local-only") {
		t.Errorf("place = %+v, want this PC for its local-only posture", preview.Place)
	}
}

// A brief whose credentials line cannot be read stays on this PC, and the
// preview says what is wrong with the line rather than that it is missing.
func TestRoutePreviewSaysWhyABriefsCredentialsCannotBeRead(t *testing.T) {
	// Arrange
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	fixtureQuota(t, &deps, "projected")
	placedProject(t, h, &deps, fleetlink.Cloud, plainManifest, runnerReady)
	brief := strings.ReplaceAll(placeBrief, "credentials: github\n", "credentials: github\ncredentials: none\n")

	// Act
	preview := routePlace(t, deps, brief)

	// Assert
	if preview.Place == nil || preview.Place.Place != fleetlink.ThisPC || !strings.Contains(preview.Place.NeedError, "more than one credentials line") {
		t.Errorf("place = %+v, want this PC and the duplicate line named", preview.Place)
	}
}

// A project set to this PC, the default, previews no place: Runs on's own
// Where decides it, as before #3400.
func TestRoutePreviewNamesNoPlaceForAProjectOnThisPC(t *testing.T) {
	// Arrange
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	fixtureQuota(t, &deps, "projected")
	placedProject(t, h, &deps, fleetlink.ThisPC, plainManifest, runnerReady)

	// Act
	preview := routePlace(t, deps, placeBrief)

	// Assert
	if preview.Place != nil {
		t.Errorf("place = %+v, want none", preview.Place)
	}
}
