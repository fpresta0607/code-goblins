package shipped

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/release"
	"github.com/fpresta0607/code-goblins/internal/shipped/shippedtest"
)

const (
	repo   = "o/site"
	commit = "c0ffee0123456789"
)

func deployed(id int, sha, ref, environment string, created time.Time) map[string]any {
	return map[string]any{"id": id, "sha": sha, "ref": ref, "environment": environment, "created_at": created}
}

func status(state, environmentURL string) map[string]any {
	return map[string]any{"state": state, "environment_url": environmentURL, "log_url": "https://github.com/o/site/actions/runs/9"}
}

func TestClassifyReadsWhatGitHubRecordsOfTheMergeCommit(t *testing.T) {
	now := time.Date(2026, 12, 3, 19, 30, 0, 0, time.UTC)
	for _, test := range []struct {
		name        string
		answers     map[string]any
		repository  string
		wantKind    string
		wantLive    string
		wantAddress string
	}{
		{"a successful deploy of the commit is live at the homepage",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{status("success", "https://site-abc.vercel.app")},
				"repos/o/site":                           map[string]any{"homepage": "https://precisiondocs.ai"},
			}, repo, KindOnMerge, LiveLive, "https://precisiondocs.ai"},
		{"with no https homepage the deploy's own address is used",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{status("success", "https://site-abc.vercel.app")},
				"repos/o/site":                           map[string]any{"homepage": "precisiondocs.ai"},
			}, repo, KindOnMerge, LiveLive, "https://site-abc.vercel.app"},
		{"a deploy still running is going live",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{status("in_progress", "")},
			}, repo, KindOnMerge, LiveGoing, ""},
		{"a deploy with no status yet is going live",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{},
			}, repo, KindOnMerge, LiveGoing, ""},
		{"a failed deploy did not go live",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{status("failure", "")},
			}, repo, KindOnMerge, LiveFailed, ""},
		{"an errored deploy did not go live",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", now)},
				"repos/o/site/deployments/5/statuses":    []any{status("error", "")},
			}, repo, KindOnMerge, LiveFailed, ""},
		{"a preview deploy of the commit is not the project going live",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "feature", "Preview", now)},
				"repos/o/site/deployments?per_page=30":   []any{},
			}, repo, KindUnseen, LiveMerged, ""},
		{"a project whose deploys carry their own commit as ref goes live on merge",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{},
				"repos/o/site/deployments?per_page=30": []any{
					deployed(4, "aaa", "aaa", "Production", now.Add(-time.Hour)),
					deployed(3, "bbb", "bbb", "Preview", now.Add(-2*time.Hour)),
				},
			}, repo, KindOnMerge, LiveGoing, ""},
		{"deploys by a later step are not live yet",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{},
				"repos/o/site/deployments?per_page=30":   []any{deployed(4, "aaa", "main", "installers", now.Add(-48*time.Hour))},
			}, repo, KindLater, LiveNot, ""},
		{"no deploys at all is unseen",
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{},
				"repos/o/site/deployments?per_page=30":   []any{},
			}, repo, KindUnseen, LiveMerged, ""},
		{"code goblins itself is read by its install, with no deploy read",
			map[string]any{}, release.Repository, KindInstall, LiveNot, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			github := &shippedtest.GitHub{Answers: test.answers}

			// Act
			reading, err := Classify(context.Background(), github, test.repository, commit)

			// Assert
			if err != nil || reading.Kind != test.wantKind || reading.Live != test.wantLive || reading.Address != test.wantAddress {
				t.Errorf("Classify = {%s %s %q} (%v), want {%s %s %q}", reading.Kind, reading.Live, reading.Address, err, test.wantKind, test.wantLive, test.wantAddress)
			}
		})
	}
}

func TestClassifyReportsARefusedRead(t *testing.T) {
	// Arrange
	refused := errors.New("GitHub answered 502")
	github := &shippedtest.GitHub{Failing: map[string]error{"repos/o/site/deployments?sha=" + commit: refused}}

	// Act
	_, err := Classify(context.Background(), github, repo, commit)

	// Assert
	if !errors.Is(err, refused) {
		t.Errorf("Classify error = %v, want the refused read", err)
	}
}

func TestWatchTurnsACardLiveOrFollowsItWithANewerDeploy(t *testing.T) {
	made := time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC)
	later := made.Add(10 * time.Minute)
	const newer = "feedface99999999"
	newerDeploys := map[string]any{
		"repos/o/site/deployments?sha=" + commit: []any{},
		"repos/o/site/deployments?per_page=30":   []any{deployed(8, newer, "main", "installers", later)},
		"repos/o/site/deployments/8/statuses":    []any{status("success", "https://site.example/app")},
		"repos/o/site":                           map[string]any{"homepage": ""},
	}
	with := func(extra map[string]any) map[string]any {
		answers := map[string]any{}
		for path, answer := range newerDeploys {
			answers[path] = answer
		}
		for path, answer := range extra {
			answers[path] = answer
		}
		return answers
	}
	for _, test := range []struct {
		name         string
		watching     Watching
		now          time.Time
		answers      map[string]any
		wantKind     string
		wantLive     string
		wantAddress  string
		wantFollowed bool
	}{
		{"a going live card turns live when its own commit deployed",
			Watching{Repository: repo, Commit: commit, Kind: KindOnMerge, Live: LiveGoing, Made: made}, later,
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", later)},
				"repos/o/site/deployments/5/statuses":    []any{status("success", "https://site-abc.vercel.app")},
				"repos/o/site":                           map[string]any{"homepage": "https://precisiondocs.ai"},
			}, KindOnMerge, LiveLive, "https://precisiondocs.ai", false},
		{"a not live card whose own commit deployed later stays and is followed by a card of its own",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "installers", later)},
				"repos/o/site/deployments/5/statuses":    []any{status("success", "https://site.example/app")},
				"repos/o/site":                           map[string]any{"homepage": ""},
			}, KindLater, LiveNot, "", true},
		{"a going live card whose own deploy failed did not go live",
			Watching{Repository: repo, Commit: commit, Kind: KindOnMerge, Live: LiveGoing, Made: made}, later,
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{deployed(5, commit, "main", "Production", later)},
				"repos/o/site/deployments/5/statuses":    []any{status("failure", "")},
			}, KindOnMerge, LiveFailed, "", false},
		{"a going live card turns live in place on a newer deploy that holds it",
			Watching{Repository: repo, Commit: commit, Kind: KindOnMerge, Live: LiveGoing, Made: made}, later,
			with(map[string]any{"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "ahead"}}),
			KindOnMerge, LiveLive, "https://site.example/app", false},
		{"a not live card stays and a follow card is made for a newer deploy that holds it",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "ahead"}}),
			KindLater, LiveNot, "", true},
		{"an identical deploy holds it too",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "identical"}}),
			KindLater, LiveNot, "", true},
		{"a newer deploy that does not hold it changes nothing",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "diverged"}}),
			KindLater, LiveNot, "", false},
		{"a newer deploy that failed changes nothing",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{"repos/o/site/deployments/8/statuses": []any{status("failure", "")}}),
			KindLater, LiveNot, "", false},
		{"a preview deploy that holds it is not the project going live",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{
				"repos/o/site/deployments?per_page=30":           []any{deployed(8, newer, "pr", "Preview", later)},
				"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "ahead"},
			}),
			KindLater, LiveNot, "", false},
		{"a deploy made before the change merged is not read, since it cannot hold it",
			Watching{Repository: repo, Commit: commit, Kind: KindLater, Live: LiveNot, Made: made}, later,
			with(map[string]any{
				"repos/o/site/deployments?per_page=30":           []any{deployed(8, newer, "main", "installers", made.Add(-time.Hour))},
				"repos/o/site/compare/" + commit + "..." + newer: map[string]any{"status": "ahead"},
			}),
			KindLater, LiveNot, "", false},
		{"a going live card with nothing after two hours becomes not live",
			Watching{Repository: repo, Commit: commit, Kind: KindOnMerge, Live: LiveGoing, Made: made}, made.Add(2*time.Hour + time.Minute),
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{},
				"repos/o/site/deployments?per_page=30":   []any{},
			}, KindLater, LiveNot, "", false},
		{"a going live card is still going live before two hours",
			Watching{Repository: repo, Commit: commit, Kind: KindOnMerge, Live: LiveGoing, Made: made}, made.Add(2*time.Hour - time.Minute),
			map[string]any{
				"repos/o/site/deployments?sha=" + commit: []any{},
				"repos/o/site/deployments?per_page=30":   []any{},
			}, KindOnMerge, LiveGoing, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			github := &shippedtest.GitHub{Answers: test.answers}

			// Act
			step, err := Watch(context.Background(), github, test.watching, test.now)

			// Assert
			if err != nil || step.Kind != test.wantKind || step.Live != test.wantLive || step.Reading.Address != test.wantAddress || (step.Follow != nil) != test.wantFollowed {
				t.Errorf("Watch = {%s %s %q follow %v} (%v), want {%s %s %q follow %v}", step.Kind, step.Live, step.Reading.Address, step.Follow != nil, err, test.wantKind, test.wantLive, test.wantAddress, test.wantFollowed)
			}
			if test.wantFollowed && step.Follow != nil && (step.Follow.Live != LiveLive || step.Follow.Address != "https://site.example/app" || step.Follow.Commit == "") {
				t.Errorf("follow reading = %+v, want it live at the newer deploy's address, naming its commit", step.Follow)
			}
		})
	}
}

func TestInstalledHoldsComparesTheRunningBuildWithTheMergeCommit(t *testing.T) {
	for _, test := range []struct {
		name    string
		version string
		answers map[string]any
		failing map[string]error
		want    bool
		wantErr bool
		asked   string
	}{
		{"a clone build is its commit", "main-2d22bd69", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...2d22bd69": map[string]any{"status": "ahead"}}, nil, true, false, "2d22bd69"},
		{"a dirty clone build is its commit", "main-2d22bd69-dirty", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...2d22bd69": map[string]any{"status": "identical"}}, nil, true, false, "2d22bd69"},
		{"a release build is its tag", "v0.5.23", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...v0.5.23": map[string]any{"status": "ahead"}}, nil, true, false, "v0.5.23"},
		{"a version without its v is its tag", "0.5.23", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...v0.5.23": map[string]any{"status": "identical"}}, nil, true, false, "v0.5.23"},
		{"a build behind the commit does not hold it", "v0.5.22", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...v0.5.22": map[string]any{"status": "behind"}}, nil, false, false, "v0.5.22"},
		{"a diverged build does not hold it", "main-2d22bd69", map[string]any{"repos/" + release.Repository + "/compare/" + commit + "...2d22bd69": map[string]any{"status": "diverged"}}, nil, false, false, "2d22bd69"},
		{"a tag GitHub does not know holds nothing", "v0.5.99", map[string]any{}, nil, false, false, "v0.5.99"},
		{"a dev build names no commit", "dev", map[string]any{}, nil, false, false, ""},
		{"a read that fails is an error", "v0.5.23", nil, map[string]error{"repos/" + release.Repository + "/compare/" + commit + "...v0.5.23": errors.New("GitHub answered 502")}, false, true, "v0.5.23"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			github := &shippedtest.GitHub{Answers: test.answers, Failing: test.failing}

			// Act
			holds, err := InstalledHolds(context.Background(), github, commit, test.version)

			// Assert
			if holds != test.want || (err != nil) != test.wantErr {
				t.Errorf("InstalledHolds(%q) = %t (%v), want %t, error %t", test.version, holds, err, test.want, test.wantErr)
			}
			if asked := github.Asked(); test.asked == "" && len(asked) != 0 {
				t.Errorf("a version with no commit asked GitHub %q", asked)
			}
		})
	}
}
