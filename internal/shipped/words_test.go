package shipped

import (
	"slices"
	"testing"
)

func lines(behind bool, texts ...string) []Change {
	changes := make([]Change, len(texts))
	for i, text := range texts {
		changes[i] = Change{Line: text, Behind: behind, Number: 100 + i}
	}
	return changes
}

func TestDescribeWordsEachCard(t *testing.T) {
	two := lines(false, "A.", "B.")
	for _, test := range []struct {
		name                     string
		card                     Card
		title, status, tone, why string
	}{
		{"one change is its own line as the title",
			Card{Project: "Code Goblins", Kind: KindLater, Live: LiveNot, Changes: lines(false, "The window opens inside your screen.")},
			"The window opens inside your screen", "Not live yet", ToneWait, "It goes live by a deploy step of its own. A card follows when it does."},
		{"going live waits with no why",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveGoing, Changes: two},
			"2 changes merged into Pd", "Going live", ToneWait, ""},
		{"live names the host of its address",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveLive, Address: "https://precisiondocs.ai/", Changes: two},
			"2 changes are live on Pd", "Live at precisiondocs.ai", ToneOn, ""},
		{"live with no address says only live",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveLive, Changes: two},
			"2 changes are live on Pd", "Live", ToneOn, ""},
		{"a failed deploy is red",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveFailed, Changes: two},
			"2 changes merged into Pd", "Did not go live", ToneBad, "Its deploy failed on GitHub."},
		{"a later deploy not yet seen",
			Card{Project: "Siq", Kind: KindLater, Live: LiveNot, Changes: two},
			"2 changes merged into Siq", "Not live yet", ToneWait, "It goes live by a deploy step of its own. A card follows when it does."},
		{"an on-merge card that saw no deploy reads as later",
			Card{Project: "Siq", Kind: KindLater, Live: LiveNot, Changes: two},
			"2 changes merged into Siq", "Not live yet", ToneWait, "It goes live by a deploy step of its own. A card follows when it does."},
		{"code goblins is not on your PC yet",
			Card{Project: "Code Goblins", Kind: KindInstall, Live: LiveNot, Changes: lines(false, "A.", "B.", "C.")},
			"3 changes merged into Code Goblins", "Not on your PC yet", ToneWait, "It reaches your PC with the next Code Goblins update. A card follows when it is installed."},
		{"an unseen project says merged",
			Card{Project: "Ap Flow", Kind: KindUnseen, Live: LiveMerged, Changes: two},
			"2 changes merged into Ap Flow", "Merged", ToneOff, "The fleet cannot see when this project goes live."},
		{"a follow card of a later deploy",
			Card{Project: "Siq", Kind: KindLater, Live: LiveLive, IsFollow: true, Address: "https://siq.example/app", Changes: two},
			"2 changes are now live on Siq", "Live at siq.example", ToneOn, ""},
		{"a follow card of an install",
			Card{Project: "Code Goblins", Kind: KindInstall, Live: LiveLive, IsFollow: true, Version: "0.5.23", Changes: two},
			"2 changes are now on your PC", "Live with Code Goblins 0.5.23", ToneOn, ""},
		{"only behind changes are counted in the title",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveLive, Address: "https://pd.ai", Changes: lines(true, "x", "y", "z")},
			"3 behind-the-scenes changes merged into Pd", "Live at pd.ai", ToneOn, ""},
		{"one behind change is singular",
			Card{Project: "Pd", Kind: KindUnseen, Live: LiveMerged, Changes: lines(true, "x")},
			"1 behind-the-scenes change merged into Pd", "Merged", ToneOff, "The fleet cannot see when this project goes live."},
		{"behind changes join the count of a mixed card",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveGoing, Changes: append(lines(false, "A.", "B."), lines(true, "t")...)},
			"3 changes merged into Pd", "Going live", ToneWait, ""},
		{"a single user line beside behind ones is the title",
			Card{Project: "Pd", Kind: KindOnMerge, Live: LiveGoing, Changes: append(lines(false, "Site planning can lay out an office building."), lines(true, "t")...)},
			"Site planning can lay out an office building", "Going live", ToneWait, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			words := Describe(test.card)

			// Assert
			if words.Title != test.title || words.Status != test.status || words.Tone != test.tone || words.Why != test.why {
				t.Errorf("Describe = {%q, %q, %q, %q}, want {%q, %q, %q, %q}", words.Title, words.Status, words.Tone, words.Why, test.title, test.status, test.tone, test.why)
			}
		})
	}
}

func TestDescribeDetailsNameTheTrainCommitDeployAndVersion(t *testing.T) {
	for _, test := range []struct {
		name string
		card Card
		want []string
	}{
		{"a train with its commit and pull requests",
			Card{Kind: KindLater, Live: LiveNot, Train: "code-goblins-1", Commit: "7244d9f1234567890", Changes: []Change{{Number: 3292}, {Number: 3301}}},
			[]string{"Merge train code-goblins-1, merge commit 7244d9f", "Pull requests 3292, 3301"}},
		{"one pull request with no train",
			Card{Kind: KindUnseen, Live: LiveMerged, Commit: "abcdef0123", Changes: []Change{{Number: 7}}},
			[]string{"Merge commit abcdef0", "Pull request 7"}},
		{"a deploy names its environment and page",
			Card{Kind: KindOnMerge, Live: LiveLive, Address: "https://a.ai", Commit: "abcdef0123", Environment: "Production", Page: "https://github.com/o/r/actions/runs/1", Changes: []Change{{Number: 7}}},
			[]string{"Merge commit abcdef0", "Pull request 7", "Deploy environment Production, https://github.com/o/r/actions/runs/1"}},
		{"an install not yet live says how it becomes live",
			Card{Kind: KindInstall, Live: LiveNot, Commit: "abcdef0123", Changes: []Change{{Number: 7}}},
			[]string{"Merge commit abcdef0", "Pull request 7", "Live means installed by goblins update."}},
		{"an install follow names the version",
			Card{Kind: KindInstall, Live: LiveLive, IsFollow: true, Version: "main-2d22bd69", Commit: "abcdef0123", Changes: []Change{{Number: 7}}},
			[]string{"Merge commit abcdef0", "Pull request 7", "Installed main-2d22bd69, which holds merge commit abcdef0."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Describe(test.card).Details; !slices.Equal(got, test.want) {
				t.Errorf("Details = %q, want %q", got, test.want)
			}
		})
	}
}
