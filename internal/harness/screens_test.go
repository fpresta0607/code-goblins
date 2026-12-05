package harness

import (
	"slices"
	"strings"
	"testing"
)

// Claude's trust dialog focuses "No, exit" first. Only the focus on "Yes, I
// trust this folder" is its answer, and the dialog is recognized however its
// sentence wraps. Claude Code marks the focus with ❯ in a terminal it knows
// draws Unicode and with > in any other, as in a native terminal, whose
// environment names no such terminal: live on 2026-10-01, Claude Code 2.1.287
// in a native goblin's terminal drew "> No, exit".
func TestClaudesTrustDialogIsAnsweredOnlyOnYes(t *testing.T) {
	screens, _ := NativeScreens(Claude)
	for name, test := range map[string]struct {
		screen []string
		answer bool
	}{
		"focus on No, exit":       {[]string{" Quick safety check: Is this a project you created or one you", "trust? (Like your own code, a", " ❯ No, exit", "   Yes, I trust this folder"}, false},
		"focus on Yes":            {[]string{" Quick safety check: Is this a project you created or one you trust?", "   No, exit", " ❯ Yes, I trust this folder"}, true},
		"ASCII focus on No, exit": {[]string{" Do you trust the files in this folder?", " Claude Code'll be able to read, edit, and execute files here.", " Security guide", " > No, exit", "   Yes, I trust this folder", " Enter to confirm · Esc to cancel"}, false},
		"ASCII focus on Yes":      {[]string{" Do you trust the files in this folder?", " Security guide", "   No, exit", " > Yes, I trust this folder", " Enter to confirm · Esc to cancel"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			dialog, found := screens.Dialog(test.screen)
			if !found {
				t.Fatalf("Dialog(%q) found none, want the trust dialog", test.screen)
			}
			focused, ok := dialog.Focused(test.screen)
			if !ok {
				t.Fatalf("Focused(%q) cannot read the focus, want the focused option", test.screen)
			}
			if answer := dialog.Chosen(focused); answer != test.answer {
				t.Errorf("focused %q (%v): answer = %v, want %v", focused, ok, answer, test.answer)
			}
		})
	}
}

// Codex's update prompt is answered with Skip, never Update now or Skip until
// next version, and its hook review prompt only with Continue without
// trusting, never Review hooks or Trust all, its summary row saying how many
// hooks were left untrusted.
func TestCodexsUpdatePromptIsAnsweredOnlyWithSkip(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	update := []string{"  ✨ Update available! 0.154.0 -> 0.157.0", "", "  1. Update now (runs `npm install -g @openai/codex`)", "  2. Skip", "  3. Skip until next version"}
	for focus, want := range map[int]bool{2: false, 3: true, 4: false} {
		screen := append([]string(nil), update...)
		screen[focus] = "› " + screen[focus][2:]
		dialog, found := screens.Dialog(screen)
		focused, ok := dialog.Focused(screen)
		if !found || !ok || dialog.Chosen(focused) != want {
			t.Errorf("focus on %q: dialog %q, chosen %v; want %v", focused, dialog.Name, dialog.Chosen(focused), want)
		}
	}
	hooks := []string{"  Hooks need review", "  2 hooks are new or changed.", "› 1. Review hooks", "  2. Trust all and continue", "  3. Continue without trusting (hooks won't run)", "", "Press enter to confirm or esc to go back"}
	dialog, found := screens.Dialog(hooks)
	for option, want := range map[string]bool{"1. Review hooks": false, "2. Trust all and continue": false, "3. Continue without trusting (hooks won't run)": true} {
		if !found || dialog.Chosen(option) != want {
			t.Errorf("hook review prompt (found %v) chooses %q: %v, want %v", found, option, dialog.Chosen(option), want)
		}
	}
	if dialog.Summary == nil || dialog.Summary.FindString(strings.Join(hooks, "\n")) != "2 hooks are new or changed" {
		t.Errorf("hook review summary = %v, want it to find \"2 hooks are new or changed\"", dialog.Summary)
	}
}

// Codex 0.160 asks whether to trust a folder it was never told to trust with
// a new prompt, captured live on 2026-10-07 when a spawn into a new project
// gave up on it after two minutes. It is answered as the older directory
// trust prompt is, with Trust and continue, never Quit, however its sentence
// wraps; Escape would quit Codex.
func TestCodexsFolderTrustPromptIsAnsweredWithTrustAndContinue(t *testing.T) {
	// Arrange
	screens, _ := NativeScreens(Codex)
	prompt := []string{
		"  Note: You’re in a subdirectory of a Git project. Trusting will apply to the repository root:",
		`  c:\users\o\appdata\local\temp\esc-proof\projects\esc-proof`,
		"",
		"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings. Folder settings",
		"  can run code automatically, even without a model request. Continue only if you trust these files. Your trust",
		"  decision will be saved.",
		"",
		"› 1. Trust and continue",
		"  2. Quit",
		"",
		"  enter continue · esc quit",
	}
	wrapped := []string{"  Trust this", "  folder? Codex can read, edit, and run files here.", "  1. Trust and continue", "› 2. Quit", "  enter continue · esc quit"}
	for name, test := range map[string]struct {
		screen []string
		chosen bool
	}{
		"focus on Trust and continue": {prompt, true},
		"wrapped, focus on Quit":      {wrapped, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			dialog, found := screens.Dialog(test.screen)
			focused, ok := dialog.Focused(test.screen)

			// Assert
			if !found || !ok {
				t.Fatalf("Dialog = %q (found %v), focus %q (read %v); want the folder trust prompt with its focus read", dialog.Name, found, focused, ok)
			}
			if dialog.Chosen(focused) != test.chosen {
				t.Errorf("focus on %q: chosen %v, want %v", focused, dialog.Chosen(focused), test.chosen)
			}
			if screens.IsReady(test.screen) {
				t.Error("the prompt reads as Codex's composer waiting for input")
			}
		})
	}
}

// Codex draws its optional Daybreak offer above its composer rather than in
// its place, and the console keeps the rows of an offer an earlier redraw
// dismissed, which no key reaches. Its rows are never a dialog: the composer
// under them reads ready and empty to every reader, and only Offer names the
// offer, for the one Escape a delivery presses before it types (#1556).
func TestCodexsInlineOfferNeverHoldsItsComposerBack(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for name, test := range map[string]struct {
		rows      []string
		isOffered bool
	}{
		"offer":                       {[]string{"Set up security for Daybreak mode", "Set up Advanced Account Security with a hardware security key.", "› 1. Set up security", "Press a number to choose · esc to dismiss · type to continue"}, true},
		"wrapped offer":               {[]string{"Set up security for", "Daybreak mode", "› 1. Set up security", "Press a number to choose · esc to", "dismiss · type to continue"}, true},
		"earlier title in transcript": {[]string{"Set up security for Daybreak mode"}, false},
		"title without the optional offer footer": {[]string{"Set up security for Daybreak mode", "esc to dismiss"}, false},
		"another security screen":                 {[]string{"Set up Advanced Account Security", "esc to dismiss"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			rows := append(test.rows, "› Ask Codex to do anything", "100% context left")

			// Act
			dialog, isDialog := screens.Dialog(rows)
			offer, isOffered := screens.Offer(rows)

			// Assert
			if isDialog {
				t.Errorf("the screen reads as %s", dialog.Name)
			}
			if isOffered != test.isOffered {
				t.Errorf("offer found %v, want %v", isOffered, test.isOffered)
			}
			if offer.Chosen("1. Set up security") {
				t.Error("security enrollment is never an automatic answer")
			}
			if !screens.IsIdleAtEmptyComposer(rows) || screens.IsAsking(rows) || screens.IsOpen(rows) {
				t.Errorf("idle at an empty composer %v, asking %v, open %v; want only idle", screens.IsIdleAtEmptyComposer(rows), screens.IsAsking(rows), screens.IsOpen(rows))
			}
		})
	}
}

// Offer names an offer a delivery may press Escape at only while that key
// can still be the offer's: Escape is a startup dialog's own key, where the
// folder trust prompt quits Codex, a draft's once the composer holds one, and
// a turn's interrupt while one runs (#1432).
func TestAnInlineOfferIsLiveOnlyOverAnIdleEmptyComposer(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	offer := []string{"Set up security for Daybreak mode", "", "› 1. Set up security", "", "Press a number to choose · esc to dismiss · type to continue", ""}
	trust := []string{"  Do you trust the contents of this directory? Working with untrusted contents comes with higher risk of prompt", "  injection. Trusting the directory allows project-local config, hooks, and exec policies to load.", "", "› 1. Yes, continue", "  2. No, quit", "", "  Press enter to continue"}
	for name, test := range map[string]struct {
		rows   []string
		isLive bool
	}{
		"over an empty composer":  {[]string{"› Ask Codex to do anything", "100% context left"}, true},
		"over a draft":            {[]string{"› 1) run the tests", "", "100% context left"}, false},
		"over a startup dialog":   {trust, false},
		"while a turn runs":       {[]string{"• Working (5s • esc to interrupt)", "› Ask Codex to do anything", "100% context left"}, false},
		"with no composer at all": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			rows := append(slices.Clone(offer), test.rows...)

			// Act
			_, isLive := screens.Offer(rows)

			// Assert
			if isLive != test.isLive {
				t.Errorf("Offer = %v, want %v", isLive, test.isLive)
			}
		})
	}
}

// Pi's project trust prompt, captured on pi 0.85.1 started without --approve,
// focuses "Trust" first and is answered only with "Trust (this session
// only)", which saves nothing to pi's trust store.
func TestPisTrustPromptIsAnsweredOnlyForThisSession(t *testing.T) {
	screens, _ := NativeScreens(Pi)
	screen := []string{" Trust project folder?", " C:\\dev\\app", "", " This allows pi to load .pi settings and resources, install missing project packages, and execute project extensions.", "", " → Trust", " Trust parent folder", " (C:\\dev)", " Trust (this session only)", " Do not trust", " Do not trust (this session only)", "", " ↑↓ navigate enter select escape/ctrl+c cancel"}

	dialog, found := screens.Dialog(screen)
	focused, ok := dialog.Focused(screen)

	if !found || !ok || focused != "Trust" {
		t.Fatalf("Dialog found %v, focused %q (%v); want the trust prompt focused on \"Trust\"", found, focused, ok)
	}
	for option, want := range map[string]bool{"Trust": false, "Trust parent folder": false, "Trust (this session only)": true, "Do not trust": false, "Do not trust (this session only)": false} {
		if got := dialog.Chosen(option); got != want {
			t.Errorf("Chosen(%q) = %v, want %v", option, got, want)
		}
	}
}

// Each harness's composer reads as ready only while no turn runs.
func TestAComposerIsReadyOnlyWhileNoTurnRuns(t *testing.T) {
	for kind, test := range map[Kind]struct {
		ready, working []string
	}{
		Claude: {
			ready:   []string{"❯ Try \"fix typecheck errors\"", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
			working: []string{"✽ Reticulating…", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		},
		Codex: {
			ready:   []string{"• Working tree is clean and all tests pass.", "› Ask Codex to do anything", "  100% context left"},
			working: []string{"• Working (12s • esc to", "› Ask Codex to do anything", "  100% context left"},
		},
		Pi: {
			ready:   []string{"────", "0.0%/1.0M (auto)                    (openrouter) z-ai/glm-5.3-flash • high"},
			working: []string{"── ⠸ Working ──", "0.0%/1.0M (auto)                    (openrouter) z-ai/glm-5.3-flash • high"},
		},
	} {
		screens, _ := NativeScreens(kind)
		if !screens.IsReady(test.ready) || screens.IsWorking(test.ready) {
			t.Errorf("%s: %q reads as ready %v, working %v; want ready", kind, test.ready, screens.IsReady(test.ready), screens.IsWorking(test.ready))
		}
		if screens.IsReady(test.working) || !screens.IsWorking(test.working) {
			t.Errorf("%s: %q reads as ready %v, working %v; want working", kind, test.working, screens.IsReady(test.working), screens.IsWorking(test.working))
		}
	}
}

// A harness that waits on an answer at a screen of its own, which only its
// terminal takes, asks: a dialog it is known to draw, or Claude Code's list
// of numbered choices with one focused while no composer, footer or turn
// shows. The permission prompt is Claude Code 2.1.302's, recorded in a native
// terminal on 2026-10-17. A numbered prompt or reply above a waiting
// composer, a dialog's words a diff quotes above it, and a turn under a list
// never ask, and a mode a reply names above a list never stops it asking. The
// quoting diff and the reply are made up.
func TestAHarnessAsksAtItsOwnScreenOnlyWhileItsChoicesWaitWithNoComposer(t *testing.T) {
	permission := []string{"❯ Create a file named nine.txt containing the word nine.", "", "● Write(nine.txt)", "", strings.Repeat("─", 56), " Create file", " nine.txt", strings.Repeat("╌", 56), "  1 nine", strings.Repeat("╌", 56),
		" Do you want to create nine.txt?", " ❯ 1. Yes", "   2. Yes, and switch to accept edits (auto-approve file", "      edits and common file commands) for this session", "      (shift+tab)", "   3. No", ""}
	composer := []string{strings.Repeat("─", 56), "❯ ", strings.Repeat("─", 56), "  ⏵⏵ auto mode on (shift+tab to cycle)"}
	quoted := []string{"● Update(internal/harness/screens.go)", "  ⎿  Updated internal/harness/screens.go with 1 addition", `      84    Markers: []string{"Is this a project you created or one you trust?", "Do you trust the files in this folder?"},`, "",
		strings.Repeat("─", 56), "❯ ", strings.Repeat("─", 56), "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}
	named := []string{"● This session runs with manual mode on, so each write asks first.", "", "● Write(nine.txt)", " Do you want to create nine.txt?", " ❯ 1. Yes", "   2. No"}
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		asks   bool
	}{
		"Claude Code's permission prompt":              {Claude, permission, true},
		"its prompt with the focus on No":              {Claude, []string{" Do you want to create nine.txt?", "   1. Yes", "   2. Yes, and switch to accept edits", " ❯ 3. No"}, true},
		"its prompt where no Unicode is drawn":         {Claude, []string{" Do you want to proceed?", " > 1. Yes", "   2. No"}, true},
		"its trust dialog":                             {Claude, []string{" Do you trust the files in this folder?", " > No, exit", "   Yes, I trust this folder"}, true},
		"a numbered prompt above the waiting composer": {Claude, append([]string{"❯ 1. Fix the bug", "  2. Then test it", ""}, composer...), false},
		"a reply's numbered list above the composer":   {Claude, append([]string{"● Next:", "  1. Read the file", "  2. Fix it"}, composer...), false},
		"a turn under the list":                        {Claude, append(append([]string{}, permission...), "✽ Pondering… (esc to interrupt)"), false},
		"a quoted trust dialog above the composer":     {Claude, quoted, false},
		"a mode a reply names above its prompt":        {Claude, named, true},
		"a lone focused line":                          {Claude, []string{" ❯ 1. Yes"}, false},
		"Codex's update prompt":                        {Codex, []string{"Update available!", "› 1. Update now", "  2. Skip"}, true},
		"a list Codex is not known to ask on":          {Codex, []string{"› 1. Yes", "  2. No"}, false},
		"nothing":                                      {Claude, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			screens, _ := NativeScreens(test.kind)
			if asks := screens.IsAsking(test.screen); asks != test.asks {
				t.Errorf("%q asks %v; want %v", test.screen, asks, test.asks)
			}
		})
	}
}

// A harness has a screen of its own open in its input line's place while no
// row of its composer's footer shows and no turn runs, as Claude Code draws a
// picker, a panel or a question, and nothing open once its input line is
// back, a turn running over it or not. A footer the conversation above a
// panel quotes leaves the panel open. The permission prompt and the footer
// are Claude Code 2.1.302's recorded rows, and the picker and the panel are
// made up in the shape of its model picker and its permissions panel.
func TestAHarnessHasItsOwnScreenOpenOnlyWhileItsInputLineIsGone(t *testing.T) {
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	permission := []string{"● Write(nine.txt)", " Do you want to create nine.txt?", " ❯ 1. Yes", "   2. No"}
	picker := []string{"● Done. The branch is pushed.", "", " Select model", " Switch between Claude models.", "", " ❯ 1. Default (recommended)", "   2. Sonnet", "   3. Haiku", "", " Enter to confirm · Esc to exit"}
	panel := []string{"● Done. The branch is pushed.", "", " Permissions:  Allow   Ask   Deny   Workspace", "", "  ❯ Add a new rule…", "    Bash(go test:*)", "    Read(./**)", "", " Press ↑↓ to navigate · Enter to select · Esc to cancel"}
	quoted := append([]string{"● Its footer reads ⏵⏵ bypass permissions on (shift+tab to cycle) while it waits."}, panel[1:]...)
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		open   bool
	}{
		"its permission prompt":                   {Claude, permission, true},
		"its model picker":                        {Claude, picker, true},
		"its permissions panel":                   {Claude, panel, true},
		"a footer a reply quotes above its panel": {Claude, quoted, true},
		"its composer with an update line":        {Claude, claudeScreen([]string{"● Done. The branch is pushed."}, footer, "  ✓ Update installed · Restart to update"), false},
		"its composer":                            {Claude, claudeScreen([]string{"● Done. The branch is pushed."}, footer), false},
		"a turn over its composer":                {Claude, claudeScreen([]string{"✽ Reticulating… (3s · esc to interrupt)"}, footer), false},
		"a turn with no composer":                 {Claude, []string{"✽ Reticulating… (3s · esc to interrupt)"}, false},
		"a blank screen":                          {Claude, []string{"", "   ", ""}, false},
		"Codex at its composer":                   {Codex, []string{"• ok", "› Ask Codex to do anything", "  gpt-6-astra low · ~"}, false},
		"a harness it cannot read":                {Kind("other"), picker, false},
	} {
		t.Run(name, func(t *testing.T) {
			screens, _ := NativeScreens(test.kind)
			if open := screens.IsOpen(test.screen); open != test.open {
				t.Errorf("%q open %v; want %v", test.screen, open, test.open)
			}
		})
	}
}

// Claude Code's footer names the session's permission mode, which a CEO the
// Overlord opens chooses for itself, so its composer reads as ready, and its
// turn as working, in every mode. The rows are Claude Code 2.1.302's, read
// from its build; the manual one is a live capture's, where it holds no
// cycle hint.
func TestClaudeCodesComposerIsReadInEveryPermissionMode(t *testing.T) {
	screens, _ := NativeScreens(Claude)
	for mode, footer := range map[string]string{
		"manual":             "⏸ manual mode on · ? for shortcuts · ← 2 agents",
		"plan":               "⏸ plan mode on (shift+tab to cycle)",
		"accept edits":       "⏵⏵ accept edits on (shift+tab to cycle)",
		"bypass permissions": "⏵⏵ bypass permissions on (shift+tab to cycle)",
		"don't ask":          "⏵⏵ don't ask on (shift+tab to cycle)",
		"auto":               "⏵⏵ auto mode on (shift+tab to cycle)",
	} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			idle := claudeScreen([]string{"● Done. The branch is pushed."}, footer)
			working := claudeScreen([]string{"✽ Reticulating… (3s · esc to interrupt)"}, footer)

			// Act
			idleReady, workingReady := screens.IsReady(idle), screens.IsReady(working)

			// Assert
			if !idleReady || !screens.ComposerEmpty(idle) {
				t.Errorf("idle under %q: ready %v, empty %v; want an empty composer ready for input", footer, idleReady, screens.ComposerEmpty(idle))
			}
			if workingReady || !screens.IsWorking(working) {
				t.Errorf("in a turn under %q: ready %v, working %v; want working", footer, workingReady, screens.IsWorking(working))
			}
		})
	}
}

// Codex 0.154's composer, captured live on a native terminal: its footer names
// the model and folder, not the context left, so the empty composer's
// placeholder is what shows it ready, at start and after a turn; its working
// row's glyph alternates between • and ◦.
func TestCodexsLiveComposerIsReadyAndItsTurnIsWorking(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	footer := "  gpt-6-astra low · ~\\AppData\\Local\\Temp\\ceo-codex-proof\\projects\\proof\\.worktrees\\cxprobe"
	for name, test := range map[string]struct {
		screen         []string
		ready, working bool
	}{
		"at start":       {[]string{"  Tip: Use /mcp to list configured MCP tools.", "› Ask Codex to do anything", footer}, true, false},
		"after a turn":   {[]string{"› Reply with the single word ok and nothing else.", "• ok", "› Ask Codex to do anything", footer + " · Reply with ok"}, true, false},
		"working":        {[]string{"› Reply with the single word ok and nothing else.", "• Working (0s • esc to interrupt)", "› Ask Codex to do anything", footer}, false, true},
		"working, later": {[]string{"› Reply with the single word ok and nothing else.", "◦ Working (4s • esc to interrupt)", "› Ask Codex to do anything", footer + " · renaming... ⠏"}, false, true},
		"follow-up":      {[]string{"› Reply with the single word ok and nothing else.", "• ok", "› Ask a follow-up question", footer}, true, false},
		"text typed":     {[]string{"› Reply with the single word ok and nothing else.", footer}, false, false},
	} {
		if got := screens.IsReady(test.screen); got != test.ready {
			t.Errorf("%s: ready = %v, want %v", name, got, test.ready)
		}
		if got := screens.IsWorking(test.screen); got != test.working {
			t.Errorf("%s: working = %v, want %v", name, got, test.working)
		}
	}
}

// Codex's status row is its only sign of a turn in progress, and a resumed
// conversation found in one is taken as started, so text that quotes the row
// in a shell, a reply or the composer must not read as one.
func TestCodexWorkingIsReadOnlyFromItsStatusRow(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, test := range []struct {
		row     string
		working bool
	}{
		{"Working (1m 51s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close", true},
		{"• Planning the fix (12s • esc to interrupt)", true},
		{`PS C:\proof> Write-Output "Working (1s • esc to interrupt)"`, false},
		{"The previous screen said esc to interrupt.", false},
		{"› Explain Working (1s • esc to interrupt)", false},
	} {
		t.Run(test.row, func(t *testing.T) {
			// Act
			working := screens.IsWorking([]string{test.row})

			// Assert
			if working != test.working {
				t.Fatalf("working = %v, want %v for %q", working, test.working, test.row)
			}
		})
	}
}

// Codex 0.160 on its alternate screen and pi 0.85.1 with --tui-mode
// fullscreen, as goblins and the CEO start them since 2026-10-17, read in a
// native terminal on that day: the rows a turn shows and the rows after it,
// with the scratch folder's path shortened. They read as their inline screens
// did, ready only while no turn runs.
func TestFullScreenCodexAndPiReadAsReadyOnlyWhileNoTurnRuns(t *testing.T) {
	rule := strings.Repeat("─", 40)
	codexFooter := "  ? for shortcuts                                    ⚠ 5 warnings · f2 to view"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)             (openrouter) deepseek/deepseek-v4.1-flash • high"
	for name, test := range map[string]struct {
		kind                  Kind
		screen                []string
		ready, working, empty bool
	}{
		"codex in a turn": {Codex, []string{"› Count from 1 to 300, one number per line, nothing else.", "", "", "Working (2s • esc to interrupt)", "", "", "› Ask Codex to do anything", "", `  GPT-6-Astra low · ~\work\task · ⠋`, codexFooter}, false, true, true},
		"codex after it":  {Codex, []string{"• done", "", "  Worked for 10s • 10:28 PM", "", "", "› Ask Codex to do anything", "", `  GPT-6-Astra low · ~\work\task · Count to 300`, codexFooter}, true, false, true},
		// The editor is the rows between the working border and the rule
		// under it, and holds nothing there, so it reads empty even in a
		// turn (TestPisEditorIsReadWhileItsTurnRuns).
		"pi in a turn": {Pi, []string{" Reply from 127.0.0.1: bytes=32 time<1ms TTL=128", " Elapsed 2.0s", "", "", "── ⠸ Working " + rule, "", rule, `~\work\task`, piFooter}, false, true, true},
		"pi after it":  {Pi, []string{" Took 5.7s", "", " done", "", rule, "", rule, `~\work\task`, piFooter}, true, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			ready, working, empty := screens.IsReady(test.screen), screens.IsWorking(test.screen), screens.ComposerEmpty(test.screen)

			// Assert
			if ready != test.ready || working != test.working || empty != test.empty {
				t.Fatalf("ready %v, working %v, empty %v; want %v, %v, %v", ready, working, empty, test.ready, test.working, test.empty)
			}
		})
	}
}

// After its first turn pi's footer leads with the session's token counts and
// cost, so its context meter is found anywhere in the row, as seen live on pi
// 0.85.1.
func TestPisComposerIsReadyAfterItsFirstTurn(t *testing.T) {
	screens, _ := NativeScreens(Pi)
	ready := []string{"────", "↑7.8k ↓895 R31k CH94.9% $0.003 0.8%/1.0M (auto)                                   (openrouter) z-ai/glm-5.3-flash • high"}

	if !screens.IsReady(ready) {
		t.Errorf("%q reads as not ready; want ready", ready)
	}
}

// After a compaction pi does not know its context use until the next turn and
// shows the meter as "?", as seen live on pi 0.85.1 on 2026-10-08: a pi CEO
// that read as busy there was never typed the wake its compaction raised.
func TestPisComposerIsReadyAfterACompaction(t *testing.T) {
	screens, _ := NativeScreens(Pi)
	rule := strings.Repeat("─", 40)
	ready := []string{" [compaction]", " Compacted from 5,245 tokens (ctrl+o to expand)", rule, "", rule, "↑7.0k ↓543 R9.2k CH88.2% $0.056 (sub) ?/272k (auto)                    gpt-5.5 • low"}

	if !screens.IsReady(ready) || !screens.ComposerEmpty(ready) {
		t.Errorf("%q reads as ready %v, empty %v; want both", ready, screens.IsReady(ready), screens.ComposerEmpty(ready))
	}
}

// On 2026-09-28 the monitor woke the CEO with "agent turn ended; waiting on
// input" for a native Claude Code goblin 29 minutes into one turn. Claude
// Code 2.1.283 draws its spinner from one of three glyph lists, one of them
// "·✢*✶✻✽", and a turn sampled on its "*" frame read as over, since the
// composer's footer shows throughout a turn. Every frame of every list reads
// as a turn in progress.
func TestAClaudeTurnReadsAsWorkingOnEverySpinnerFrame(t *testing.T) {
	screens, _ := NativeScreens(Claude)
	for _, glyph := range []string{"·", "✢", "✳", "*", "✶", "✻", "✽"} {
		screen := []string{glyph + " Churning… (29m 30s · ↓ 12.4k tokens · esc to interrupt)", "", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}
		if !screens.IsWorking(screen) || screens.IsReady(screen) {
			t.Errorf("a turn on the %q frame reads as working %v, ready %v; want working", glyph, screens.IsWorking(screen), screens.IsReady(screen))
		}
	}
}

// Typed text shows in a composer by its end, however the composer wraps it,
// or as a paste's placeholder.
func TestTypedTextShowsByItsEndOrAsAPaste(t *testing.T) {
	screens, _ := NativeScreens(Claude)
	typed := "Read the brief at C:\\briefs\\t1.md and follow it exactly. Report outcomes to the CEO."
	for name, test := range map[string]struct {
		screen []string
		shows  bool
	}{
		"wrapped":     {[]string{"❯ Read the brief at C:\\briefs\\t1.md and follow it", "  exactly. Report outcomes to the CEO."}, true},
		"placeholder": {[]string{"❯ [Pasted text #1 +0 lines]"}, true},
		"not typed":   {[]string{"❯ Try \"fix typecheck errors\""}, false},
		"cut short":   {[]string{"❯ Read the brief at C:\\briefs\\t1.md and follow it exactly."}, false},
	} {
		if shows := screens.Shows(test.screen, typed); shows != test.shows {
			t.Errorf("%s: Shows = %v, want %v", name, shows, test.shows)
		}
	}
}

// On 2026-11-02 the board typed the Overlord's "?" into the CEO's Claude Code,
// which took the key as its shortcut help and left its prompt line empty, and
// read the "?" as typed from the footer's "? for shortcuts", so it pressed
// Enter on nothing and the message stranded as sent. Typed text shows only in
// a composer it can read, never in the conversation or the footer around it.
func TestTypedTextShowsOnlyInAComposerItCanRead(t *testing.T) {
	rule := strings.Repeat("─", 80)
	claudeFooter := "⏸ manual mode on · ? for shortcuts"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		typed  string
		shows  bool
	}{
		"claude footer hint":         {Claude, []string{"● Shall I merge it?", "", rule, "❯ ", rule, claudeFooter}, "?", false},
		"claude composer":            {Claude, []string{"● Shall I merge it?", "", rule, "❯ ?", rule, claudeFooter}, "?", true},
		"claude queued above":        {Claude, []string{"✽ Reticulating… (esc to interrupt)", "  yes", "", rule, "❯ Press up to edit queued messages", rule, claudeFooter}, "yes", false},
		"claude paste placeholder":   {Claude, []string{"● Here is a ?", "", rule, "❯ [Pasted text #1 +3 lines]", rule, claudeFooter}, "?", true},
		"codex footer hint":          {Codex, []string{"• Is it merged?", "", "› Ask Codex to do anything", "", "  ? for shortcuts                    100% context left"}, "?", false},
		"codex composer":             {Codex, []string{"• Is it merged?", "", "› ?", "", "  ? for shortcuts                    100% context left"}, "?", true},
		"pi conversation":            {Pi, []string{"Is it merged?", rule, "", rule, piFooter}, "?", false},
		"pi composer":                {Pi, []string{"Is it merged?", rule, "?", rule, piFooter}, "?", true},
		"claude composer unreadable": {Claude, []string{"❯ ?"}, "?", true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			shows := screens.Shows(test.screen, test.typed)

			// Assert
			if shows != test.shows {
				t.Errorf("Shows(%q, %q) = %v, want %v", test.screen, test.typed, shows, test.shows)
			}
		})
	}
}

// A turn he stops hands the lines typed into it back to the prompt line,
// where the supervisor submits them only while they are all it holds,
// whitespace aside: one line, or several joined. Words of his before or after
// them, even words that end as a lone "?" does, a paste he added, or the line
// anywhere but the composer, never match.
func TestAHandedBackLineMatchesOnlyAComposerHoldingItAlone(t *testing.T) {
	rule := strings.Repeat("─", 80)
	claudeFooter := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	codexFooter := "100% context left"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind    Kind
		screen  []string
		typed   string
		matches bool
	}{
		"claude words":                   {Claude, []string{rule, "❯ stop and rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude two lines joined":        {Claude, []string{rule, "❯ check the tests", "  stop and rebase", rule, claudeFooter}, "check the tests\nstop and rebase", true},
		"claude his words after":         {Claude, []string{rule, "❯ stop and rebase and the", rule, claudeFooter}, "stop and rebase", false},
		"claude his words before":        {Claude, []string{rule, "❯ and then stop and rebase", rule, claudeFooter}, "stop and rebase", false},
		"claude a lone ?":                {Claude, []string{rule, "❯ ?", rule, claudeFooter}, "?", true},
		"claude his question after a ?":  {Claude, []string{rule, "❯ ? is the build green?", rule, claudeFooter}, "?", false},
		"claude his question before a ?": {Claude, []string{rule, "❯ is the build green ?", rule, claudeFooter}, "?", false},
		"claude his paste after":         {Claude, []string{rule, "❯ stop and rebase[Pasted text #1 +3 lines]", rule, claudeFooter}, "stop and rebase", false},
		"claude only above the composer": {Claude, []string{"❯ stop and rebase", "", rule, "❯ and the", rule, claudeFooter}, "stop and rebase", false},
		"claude composer unreadable":     {Claude, []string{"❯ stop and rebase"}, "stop and rebase", false},
		"codex words":                    {Codex, []string{"› stop and rebase", "", codexFooter}, "stop and rebase", true},
		"codex wrapped words":            {Codex, []string{"› check the tests and then stop", "  and rebase", "", codexFooter}, "check the tests and then stop and rebase", true},
		"codex his words after":          {Codex, []string{"› stop and rebase and the", "", codexFooter}, "stop and rebase", false},
		"pi words":                       {Pi, []string{rule, "stop and rebase", rule, piFooter}, "stop and rebase", true},
		"pi his paste after":             {Pi, []string{rule, "stop and rebase[paste #1 +12 lines]", rule, piFooter}, "stop and rebase", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			matches := screens.ComposerMatches(test.screen, test.typed)

			// Assert
			if matches != test.matches {
				t.Errorf("ComposerMatches(%q, %q) = %v, want %v", test.screen, test.typed, matches, test.matches)
			}
		})
	}
}

// A delivery takes its own words back off a prompt line only while they are
// all the line holds: every word, the part its harness has read or still
// shows, what is left as it gives them up a row at a time, or the placeholder
// of a paste. Words of his before or after them, his words alone, an empty
// line and one that cannot be read are never the delivery's (#2306).
func TestAPromptLineIsADeliverysOwnOnlyWhileItHoldsNothingButItsWords(t *testing.T) {
	rule := strings.Repeat("─", 80)
	claudeFooter := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	codexFooter := "100% context left"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		typed  string
		isOwn  bool
	}{
		"claude every word":            {Claude, []string{rule, "❯ stop and rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude the part read so far":  {Claude, []string{rule, "❯ stop and re", rule, claudeFooter}, "stop and rebase", true},
		"claude the rows left":         {Claude, []string{rule, "❯ check the tests", rule, claudeFooter}, "check the tests\nstop and rebase", true},
		"claude the end still in view": {Claude, []string{rule, "❯ and rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude a paste's placeholder": {Claude, []string{rule, "❯ [Pasted text #1 +3 lines]", rule, claudeFooter}, "stop and rebase", true},
		"claude his words after":       {Claude, []string{rule, "❯ stop and rebase and the", rule, claudeFooter}, "stop and rebase", false},
		"claude his words before":      {Claude, []string{rule, "❯ and then stop and rebase", rule, claudeFooter}, "stop and rebase", false},
		"claude his words alone":       {Claude, []string{rule, "❯ wait for me", rule, claudeFooter}, "stop and rebase", false},
		"claude an empty line":         {Claude, []string{rule, "❯ ", rule, claudeFooter}, "stop and rebase", false},
		"claude composer unreadable":   {Claude, []string{"❯ stop and rebase"}, "stop and rebase", false},
		"codex every word":             {Codex, []string{"› stop and rebase", "", codexFooter}, "stop and rebase", true},
		"codex his words after":        {Codex, []string{"› stop and rebase and the", "", codexFooter}, "stop and rebase", false},
		"codex an empty line it names": {Codex, []string{"› Ask Codex to do anything", "", codexFooter}, "Ask Codex to do anything about the build", false},
		"pi every word":                {Pi, []string{rule, "stop and rebase", rule, piFooter}, "stop and rebase", true},
		"pi his words after the paste": {Pi, []string{rule, "[paste #1 +12 lines] and the", rule, piFooter}, "stop and rebase", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			isOwn := screens.ComposerHoldsPartOf(test.screen, test.typed)

			// Assert
			if isOwn != test.isOwn {
				t.Errorf("ComposerHoldsPartOf(%q, %q) = %v, want %v", test.screen, test.typed, isOwn, test.isOwn)
			}
		})
	}
}

// A delivery's words are still on a prompt line while every one of them, or
// the placeholder its harness shows for them as a paste, shows there,
// whatever shows beside them: his words, or a second copy of the line in a
// read that joins two frames of a redraw (#2642). Part of them, an empty line
// and one that cannot be read do not hold them all.
func TestAPromptLineHoldsADeliverysWordsWhileEveryOneShowsOnIt(t *testing.T) {
	rule := strings.Repeat("─", 80)
	claudeFooter := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	codexFooter := "100% context left"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind      Kind
		screen    []string
		typed     string
		isHolding bool
	}{
		"claude every word":            {Claude, []string{rule, "❯ stop and rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude every word read twice": {Claude, []string{rule, "❯ stop and rebase", "❯ stop and rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude his words after":       {Claude, []string{rule, "❯ stop and rebase and the", rule, claudeFooter}, "stop and rebase", true},
		"claude every row wrapped":     {Claude, []string{rule, "❯ check the tests", "  stop and rebase", rule, claudeFooter}, "check the tests stop and rebase", true},
		"claude a paste read twice":    {Claude, []string{rule, "❯ [Pasted text #1 +3 lines]", "❯ [Pasted text #1 +3 lines]", rule, claudeFooter}, "stop\nand\nrebase\nnow", true},
		"claude a paste, his after":    {Claude, []string{rule, "❯ [Pasted text #1 +3 lines] and the", rule, claudeFooter}, "stop\nand\nrebase\nnow", true},
		"claude a paste, part typed":   {Claude, []string{rule, "❯ [Pasted text #1]rebase", rule, claudeFooter}, "stop and rebase", true},
		"claude the part read so far":  {Claude, []string{rule, "❯ stop and re", rule, claudeFooter}, "stop and rebase", false},
		"claude his words alone":       {Claude, []string{rule, "❯ wait for me", rule, claudeFooter}, "stop and rebase", false},
		"claude an empty line":         {Claude, []string{rule, "❯ ", rule, claudeFooter}, "stop and rebase", false},
		"claude composer unreadable":   {Claude, []string{"❯ stop and rebase"}, "stop and rebase", false},
		"codex every word":             {Codex, []string{"› stop and rebase", "", codexFooter}, "stop and rebase", true},
		"pi every word":                {Pi, []string{rule, "stop and rebase", rule, piFooter}, "stop and rebase", true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			isHolding := screens.ComposerHoldsAllOf(test.screen, test.typed)

			// Assert
			if isHolding != test.isHolding {
				t.Errorf("ComposerHoldsAllOf(%q, %q) = %v, want %v", test.screen, test.typed, isHolding, test.isHolding)
			}
		})
	}
}

// A line typed as a paste can come back as its harness's placeholder, which
// is handed back only while that one placeholder is all the composer holds:
// words or a second paste beside it are somebody else's.
func TestAComposerHoldsOnePasteOnlyWhileItsPlaceholderIsAllThere(t *testing.T) {
	rule := strings.Repeat("─", 80)
	claudeFooter := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	codexFooter := "100% context left"
	piFooter := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		holds  bool
	}{
		"claude one paste":             {Claude, []string{rule, "❯ [Pasted text #1 +3 lines]", rule, claudeFooter}, true},
		"claude a second paste":        {Claude, []string{rule, "❯ [Pasted text #1 +3 lines][Pasted text #2 +5 lines]", rule, claudeFooter}, false},
		"claude his words after":       {Claude, []string{rule, "❯ [Pasted text #1 +3 lines] and the", rule, claudeFooter}, false},
		"claude his words before":      {Claude, []string{rule, "❯ and the [Pasted text #1 +3 lines]", rule, claudeFooter}, false},
		"claude words alone":           {Claude, []string{rule, "❯ stop and rebase", rule, claudeFooter}, false},
		"claude composer unreadable":   {Claude, []string{"❯ [Pasted text #1 +3 lines]"}, false},
		"codex one paste":              {Codex, []string{"› [Pasted Content 1200 chars]", "", codexFooter}, true},
		"pi one paste":                 {Pi, []string{rule, "[paste #1 +12 lines]", rule, piFooter}, true},
		"pi his words after the paste": {Pi, []string{rule, "[paste #1 +12 lines] and the", rule, piFooter}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			holds := screens.ComposerHoldsOnePaste(test.screen)

			// Assert
			if holds != test.holds {
				t.Errorf("ComposerHoldsOnePaste(%q) = %v, want %v", test.screen, holds, test.holds)
			}
		})
	}
}

func TestOnlyACompleteRetainedComposerCanBeSubmittedAfterADialog(t *testing.T) {
	rule := strings.Repeat("─", 80)
	instruction := "Read the saved instruction and continue the unfinished work."
	for name, test := range map[string]struct {
		kind    Kind
		screen  []string
		matches bool
	}{
		"codex complete":                 {Codex, []string{"› " + instruction, "", "100% context left"}, true},
		"codex busy complete":            {Codex, []string{"\u2022 Working (5s \u2022 esc to interrupt)", "", "\u203a " + instruction, "", "100% context left"}, true},
		"codex busy model footer":        {Codex, []string{"\u2022 Working (5s \u2022 esc to interrupt)", "", "\u203a " + instruction, "", "  GPT-6-Astra low \u00b7 work"}, true},
		"codex blank before extra draft": {Codex, []string{"\u203a " + instruction, "", "  another instruction", "", "100% context left"}, false},
		"codex wrapped":                  {Codex, []string{"› Read the saved instruction and continue", "  the unfinished work.", "", "100% context left"}, true},
		"codex suffix only":              {Codex, []string{"› " + instruction[len(instruction)-40:], "", "100% context left"}, false},
		"codex old prompt":               {Codex, []string{"› " + instruction, "", "• Done", "› Ask Codex to do anything", "", "100% context left"}, false},
		"codex paste":                    {Codex, []string{"› [Pasted Content 58 chars]", "", "100% context left"}, false},
		"codex missing footer":           {Codex, []string{"› " + instruction, ""}, false},
		"codex under a Daybreak offer":   {Codex, []string{"Set up security for Daybreak mode", "\u203a 1. Set up security", "Press a number to choose · esc to dismiss · type to continue", "› " + instruction, "", "100% context left"}, true},
		"codex extra draft":              {Codex, []string{"› " + instruction + " do something else", "", "100% context left"}, false},
		"claude complete":                {Claude, []string{rule, "❯ " + instruction, rule, "auto mode on"}, true},
		"claude old draft":               {Claude, []string{rule, "❯ " + instruction, rule, "a reply", rule, "❯ another draft", rule, "auto mode on"}, false},
		"pi complete":                    {Pi, []string{rule, instruction, rule, "0.0%/1.0M (auto)"}, true},
		"pi partial":                     {Pi, []string{rule, "continue the unfinished work.", rule, "0.0%/1.0M (auto)"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			screens, _ := NativeScreens(test.kind)
			if got := screens.ComposerMatches(test.screen, instruction); got != test.matches {
				t.Errorf("ComposerMatches = %v, want %v", got, test.matches)
			}
		})
	}
}

func TestConversationTextIsNotAStartupDialog(t *testing.T) {
	rule := strings.Repeat("─", 80)
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
	}{
		"hook review in a turn":                {Codex, []string{"Hooks need review", "› 1. Review hooks", "enter confirm / esc skip", "• Working (0s • esc to interrupt)"}},
		"hook review above composer":           {Codex, []string{"Hooks need review", "› 1. Review hooks", "enter confirm / esc skip", "› Ask Codex to do anything", "100% context left"}},
		"old hook review above composer":       {Codex, []string{"Hooks need review", "› 1. Review hooks", "Press enter to confirm or esc to go back", "› Ask Codex to do anything", "100% context left"}},
		"Daybreak quoted in a turn":            {Codex, []string{"Set up security for Daybreak mode", "Press a number to choose · esc to dismiss · type to continue", "• Working (0s • esc to interrupt)"}},
		"Daybreak title and footer above idle": {Codex, []string{"Set up security for Daybreak mode", "Press a number to choose \u00b7 esc to dismiss \u00b7 type to continue", "", "\u203a Ask Codex to do anything", "100% context left"}},
		"Claude trust above composer":          {Claude, []string{"Do you trust the files in this folder?", "> No, exit", rule, ">", rule, "auto mode on"}},
		"Pi trust above composer":              {Pi, []string{"Trust project folder?", "→ Trust", rule, "", rule, "0.0%/1.0M (auto)"}},
	} {
		t.Run(name, func(t *testing.T) {
			screens, _ := NativeScreens(test.kind)
			if dialog, isShown := screens.Dialog(test.screen); isShown {
				t.Errorf("conversation text reads as %s", dialog.Name)
			}
		})
	}
}

func TestOnlyTheTrailingFooterBoundsTheCurrentComposer(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	instruction := "Read the saved instruction and continue the unfinished work."
	for _, footer := range []string{"100% context left", "GPT-6-Astra xhigh \u00b7 D:/x"} {
		t.Run(footer, func(t *testing.T) {
			for _, draft := range []string{instruction, "Ask Codex to do anything"} {
				rows := []string{"\u203a " + draft, "", footer, "extra retained instruction", "", "100% context left"}
				if screens.ComposerEmpty(rows) || screens.ComposerMatches(rows, instruction) {
					t.Errorf("draft %q with quoted footer %q reads as empty or exact", draft, footer)
				}
			}
		})
	}
	for _, draft := range []string{instruction, "Ask Codex to do anything"} {
		rows := []string{"\u2022 Working (5s \u2022 esc to interrupt)", "", "\u203a " + draft, "", "GPT-6-Astra xhigh \u00b7 D:/x", "? for shortcuts", ""}
		if screens.ComposerMatches(rows, instruction) != (draft == instruction) || screens.ComposerEmpty(rows) != (draft != instruction) {
			t.Errorf("genuine model and shortcuts footer obscured draft %q", draft)
		}
	}
}

// A stale wake needs evidence that the goblin is not working, and a pane that
// shows a tool or a turn running is evidence that it is, whichever harness
// drew it. The rows below are live captures: Claude Code 2.1 mid-tool and with
// a background shell its turn left running (2026-09-30), Codex 0.154's status
// row and pi 0.85.1's rule. A background shell counts only while the footer
// still counts it: the line that ended the turn keeps saying "1 shell still
// running" after the shell is gone.
func TestRunningWorkIsReadFromAnyHarnessPane(t *testing.T) {
	for name, test := range map[string]struct {
		screen  []string
		running string
	}{
		"claude tool running":        {[]string{"  Bash(npm test)", "  ⎿  Running… (22s · timeout 10m)", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"}, "⎿  Running… (22s · timeout 10m)"},
		"claude spinner":             {[]string{"✽ Skedaddling… (42m 36s · ↓ 9.8k tokens)", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, "✽ Skedaddling… (42m 36s · ↓ 9.8k tokens)"},
		"claude interrupt hint":      {[]string{"❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"}, "⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"},
		"claude background shell":    {[]string{"✻ Cooked for 23s · done 12:01 PM · 1 shell still running", "❯", "  ⏵⏵ bypass permissions on · 1 shell · ← 1 agent · ↓ to manage"}, "⏵⏵ bypass permissions on · 1 shell · ← 1 agent · ↓ to manage"},
		"claude two shells at end":   {[]string{"❯", "  ⏵⏵ bypass permissions on · 2 shells"}, "⏵⏵ bypass permissions on · 2 shells"},
		"claude monitor":             {[]string{"✻ Worked for 5m 15s · done 9:08 AM · 1 monitor still running", ">", "⏵⏵ bypass permissions on · PR #149 · 1 monitor · ← 2 agents · ↓ to manage"}, "⏵⏵ bypass permissions on · PR #149 · 1 monitor · ← 2 agents · ↓ to manage"},
		"claude shells and monitor":  {[]string{"✻ Cooked for 45s · done 10:04 AM · 4 shells, 1 monitor", "still running", ">", "⏵⏵ bypass permissions on · 4 shells, 1 monitor · …"}, "⏵⏵ bypass permissions on · 4 shells, 1 monitor · …"},
		"claude two monitors at end": {[]string{">", "⏵⏵ bypass permissions on · 2 monitors"}, "⏵⏵ bypass permissions on · 2 monitors"},
		"codex status row":           {[]string{"• Working (5s • esc to interrupt)", "› Ask Codex to do anything"}, "• Working (5s • esc to interrupt)"},
		"codex status row, wrapped":  {[]string{"◦ Working (12s • esc to", "› Ask Codex to do anything"}, "◦ Working (12s • esc to"},
		"pi rule":                    {[]string{"── ⠸ Working ──", "0.0%/1.0M (auto)"}, "── ⠸ Working ──"},
		"claude waits on an agent":   {[]string{"✻ Waiting for 1 background agent to finish", ">", "⏵⏵ bypass permissions on (shift+tab to cycle) · ← 2 agents · ↓ to manage"}, "✻ Waiting for 1 background agent to finish"},
	} {
		running, ok := RunningWork(test.screen)
		if !ok || running != test.running {
			t.Errorf("%s: RunningWork = %q, %v; want %q", name, running, ok, test.running)
		}
	}
	for name, screen := range map[string][]string{
		"claude idle, shell gone":  {"✻ Cooked for 23s · done 12:01 PM · 1 shell still running", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"claude idle":              {"● Done. The branch is pushed.", "❯ Try \"fix typecheck errors\"", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"codex idle":               {"• Working tree is clean and all tests pass.", "› Ask Codex to do anything", "  100% context left"},
		"pi idle":                  {"────", "↑7.8k ↓895 R31k CH94.9% $0.003 0.8%/1.0M (auto)"},
		"a reply naming a shell":   {"● Run it in 1 shell and report back.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"claude idle, no monitor":  {"✻ Brewed for 2s · done 12:56 AM · 1 monitor still running", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"claude idle, end wrapped": {"✻ Cooked for 45s · done 10:04 AM · 4 shells, 1 monitor", "still running", ">", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"a reply about waiting":    {"● Waiting for 1 background agent is the plan.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
	} {
		if running, ok := RunningWork(screen); ok {
			t.Errorf("%s: RunningWork = %q, want nothing running", name, running)
		}
	}
}

// HasBackgroundWork answers off the same rows RunningWork reads as background
// work, indented as a harness draws them, and never off the line that ended
// the turn or a reply that only says so.
func TestHasBackgroundWorkReadsEveryRowRunningWorkDoes(t *testing.T) {
	for name, screen := range map[string][]string{
		"agents awaited":      {"  ✻ Waiting for 1 background agent to finish", ">", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"agents and a shell":  {"· Waiting for 2 background tasks to finish", ">", "  ⏵⏵ bypass permissions on · 1 shell"},
		"a footer shell":      {">", "  ⏵⏵ bypass permissions on · 1 shell"},
		"shells and monitors": {">", "  ⏵⏵ bypass permissions on · 4 shells, 1 monitor"},
	} {
		if !HasBackgroundWork(screen) {
			t.Errorf("%s: HasBackgroundWork(%q) = false, want true", name, screen)
		}
	}
	for name, screen := range map[string][]string{
		"a turn ended, its shell gone": {"✻ Cooked for 23s · done 12:01 PM · 1 shell still running", ">", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"a reply about waiting":        {"● Waiting for 1 background agent is the plan.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
		"claude idle":                  {"● Done. The branch is pushed.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"},
	} {
		if HasBackgroundWork(screen) {
			t.Errorf("%s: HasBackgroundWork(%q) = true, want false", name, screen)
		}
	}
}

// A screen whose only movement is the harness's own clock, spinner or hint
// shows no new output, and a row written to it does: on 2026-10-08 the CEO
// was woken about 30 times for goblins whose screens were filling with test
// output, and a wedged goblin's spinner ticks on all the same.
func TestOutputDigestMovesOnlyWithOutput(t *testing.T) {
	for name, test := range map[string]struct {
		before, after []string
		isMoved       bool
	}{
		"claude tool clock":   {[]string{"  Bash(npm test)", "  ⎿  Running… (22s · timeout 10m)", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"}, []string{"  Bash(npm test)", "  ⎿  Running… (23s · timeout 10m)", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt"}, false},
		"claude spinner":      {[]string{"● Bash(go test ./...)", "✽ Skedaddling… (42m 36s · ↓ 9.8k tokens)", "❯"}, []string{"● Bash(go test ./...)", "✶ Skedaddling… (42m 37s · ↓ 9.8k tokens)", "❯"}, false},
		"codex status row":    {[]string{"• Ran go test ./...", "• Working (5s • esc to interrupt)", "› Ask Codex to do anything"}, []string{"• Ran go test ./...", "◦ Working (6s • esc to interrupt)", "› Ask Codex to do anything"}, false},
		"pi rule":             {[]string{"read file.go", "── ⠸ Working ──", "0.0%/1.0M (auto)"}, []string{"read file.go", "── ⠼ Working ──", "0.0%/1.0M (auto)"}, false},
		"claude tool output":  {[]string{"  Bash(npm test)", "  ⎿  ok 431 - board renders", "  ⎿  Running… (22s · timeout 10m)", "❯"}, []string{"  Bash(npm test)", "  ⎿  ok 432 - board renders the train", "  ⎿  Running… (23s · timeout 10m)", "❯"}, true},
		"codex command lines": {[]string{"• Running go test ./...", "  └ ok  internal/monitor 3.1s", "• Working (5s • esc to interrupt)"}, []string{"• Running go test ./...", "  └ ok  internal/supervisor 9.4s", "• Working (6s • esc to interrupt)"}, true},
		"a reply at the end":  {[]string{"● Tests pass.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, []string{"● Tests pass. Opening the pull request.", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, true},
	} {
		if isMoved := OutputDigest(test.before) != OutputDigest(test.after); isMoved != test.isMoved {
			t.Errorf("%s: output moved = %v, want %v", name, isMoved, test.isMoved)
		}
	}
}

// pi 1.4.0 draws the turn's status inside its editor's top border while a
// turn runs, as in "── ⠸ Working ──" (pi-tui's Editor.renderTopBorder with
// embedWorkingStatus), and the count of lines above it while the editor
// shows older ones, as in "─── ↑ 3 more ───". Its editor is still the rows
// between its last two borders, so the board reads a draft a person left
// there, types into an editor it proves empty, and reads typed text only
// from the editor, never from the conversation above it. Reading those rows
// as no composer at all was how a message typed into a working pi was
// submitted on words already in the transcript, and how pi's own Send now
// found no empty composer to press its key over.
func TestPisEditorIsReadWhileItsTurnRuns(t *testing.T) {
	rule := strings.Repeat("─", 120)
	footer := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	working := "── ⠸ Working " + rule
	for name, test := range map[string]struct {
		screen              []string
		empty, holds, shows bool
	}{
		"empty editor in a turn":        {[]string{" Elapsed 2.0s", "", working, "", rule, footer}, true, false, false},
		"a draft in a turn":             {[]string{working, " run the tests ", rule, footer}, false, true, true},
		"an editor showing older lines": {[]string{"─── ↑ 3 more " + rule, "last line", rule, footer}, false, true, false},
		"his words only in the reply":   {[]string{" run the tests", working, "", rule, footer}, true, false, false},
		"an idle empty editor":          {[]string{" Done.", rule, "  ", rule, footer}, true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(Pi)

			// Act
			empty, holds := screens.ComposerEmpty(test.screen), screens.ComposerHoldsText(test.screen)
			shows := screens.Shows(test.screen, "run the tests")

			// Assert
			if empty != test.empty || holds != test.holds {
				t.Errorf("ComposerEmpty = %v, ComposerHoldsText = %v; want %v and %v", empty, holds, test.empty, test.holds)
			}
			if shows != test.shows {
				t.Errorf("Shows(%v, %q) = %v, want %v", test.screen, "run the tests", shows, test.shows)
			}
		})
	}
}

// Text is typed into a CEO's composer only while it holds nothing, so a line
// somebody left unsent is never typed over: Codex shows its placeholder only
// while its composer is empty, and pi's editor is the rows between its last
// two rules. A harness whose empty composer is not known never reads empty.
func TestAComposerReadsEmptyOnlyWhileItHoldsNothing(t *testing.T) {
	rule := strings.Repeat("─", 40)
	footer := "↑7.8k ↓895 R31k CH94.9% $0.003 0.8%/1.0M (auto)"
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		empty  bool
	}{
		"codex placeholder":                         {Codex, []string{"• ok", "› Ask Codex to do anything", "  gpt-6-astra low · work"}, true},
		"codex follow-up":                           {Codex, []string{"• ok", "› Ask a follow-up question", "  gpt-6-astra low · work"}, true},
		"codex old placeholder above partial draft": {Codex, []string{"\u203a Ask Codex to do anything", "\u2022 Earlier quoted composer", "", "\u203a partial draft", "", "100% context left"}, false},
		"codex old placeholder above bare prompt":   {Codex, []string{"\u203a Ask Codex to do anything", "\u2022 Earlier quoted composer", "", "\u203a", "", "100% context left"}, false},
		"codex busy empty":                          {Codex, []string{"\u2022 Working (5s \u2022 esc to interrupt)", "", "\u203a Ask Codex to do anything", "", "100% context left"}, true},
		"codex placeholder with continued draft":    {Codex, []string{"\u203a Ask Codex to do anything", "  continued draft", "", "100% context left"}, false},
		"codex placeholder without footer":          {Codex, []string{"\u203a Ask Codex to do anything"}, false},
		"codex text typed":                          {Codex, []string{"• ok", "› Reply with ok", "  gpt-6-astra low · work"}, false},
		"pi empty editor":                           {Pi, []string{"Done.", rule, "  ", rule, footer}, true},
		"pi text typed":                             {Pi, []string{"Done.", rule, " run the tests ", rule, footer}, false},
		"pi two lines typed":                        {Pi, []string{rule, "first", "second", rule, footer}, false},
		"pi editor scrolled":                        {Pi, []string{"─── ↑ 3 more ───────────────", "last line", rule, footer}, false},
		"pi rule missing":                           {Pi, []string{"Done.", footer}, false},
		"claude is never typed in":                  {Claude, []string{"❯ ", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, false},
		"unknown composer":                          {Kind("unknown"), []string{"❯ "}, false},
	} {
		screens, _ := NativeScreens(test.kind)
		if got := screens.ComposerEmpty(test.screen); got != test.empty {
			t.Errorf("%s: ComposerEmpty = %v, want %v", name, got, test.empty)
		}
	}
}

func TestCodexDisplayNameFooterDoesNotBecomeAnUnsentDraft(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, footer := range []string{
		"  GPT-6.1 Terra xhigh \u00b7 C:\\proof \u00b7 Register CEO and handle messages",
		"  GPT-6.1 Sol high \u00b7 C:\\proof \u00b7 A follow-up",
	} {
		t.Run(footer, func(t *testing.T) {
			// Arrange
			rows := []string{"\u203a Ask Codex to do anything", "", footer, "  ? for shortcuts                  \u26a0 8 warnings \u00b7 f2 to view"}

			// Act and assert
			if !screens.ComposerEmpty(rows) || screens.ComposerHoldsText(rows) {
				t.Fatal("the empty live Codex composer reads as holding an unsent draft")
			}
			rows[0] = "\u203a preserve my unfinished thought"
			if screens.ComposerEmpty(rows) || !screens.ComposerHoldsText(rows) {
				t.Fatal("an actual draft was not preserved")
			}
			if !screens.ComposerMatches(rows, "preserve my unfinished thought") {
				t.Fatal("the display footer was included in the draft")
			}
		})
	}
}

func TestCodexWarningFooterBoundsTheCurrentComposer(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	const model = "  GPT-6.2 Sol medium · example-project · Inspect the"
	const narrowHints = "  ← for agents              ⚠ 3 warnings · f2 to view"
	const compactHints = "  ← for agents                ⚠ 3 · f2"
	const wideHints = "  ← for agents · ? for shortcuts          ⚠ 3 warnings · f2 to view"
	for _, test := range []struct {
		name   string
		footer []string
	}{
		{"wide", []string{model + " queue", wideHints}},
		{"wide without agent shortcut", []string{model + " queue", "  ? for shortcuts                         ⚠ 1 warning · f2 to view"}},
		{"status line disabled", []string{"  ? for shortcuts                         ⚠ 3 warnings · f2 to view"}},
		{"wrapped before the last word", []string{model, "  queue", narrowHints}},
		{"wrapped before the project name", []string{"  GPT-6.2 Sol medium ·", "  averylongprojectname", "  ← for agents         ⚠ 3 · f2"}},
		{"wrapped at repeated spaces", []string{"  GPT-6.2 Sol medium · long", "  name", "  ← for agents         ⚠ 3 · f2"}},
		{"three status rows", []string{"  GPT-6.2 Sol medium ·", "  averylongprojectname · Inspect", "  the queue", "  ← for agents         ⚠ 3 · f2"}},
		{"three status rows with separators in the middle", []string{"  GPT-6.2 Sol medium", "  · project · Inspect", "  the queue", "            ⚠ 3 · f2"}},
		{"wrapped before the next status item", []string{"  GPT-6.2 Sol medium · example-project", "  · Inspect the queue", compactHints}},
		{"wrapped without agent shortcut", []string{"  GPT-6.2 Sol medium · lab", "  · Inspect the queue", "                  ⚠ 3 · f2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows := append([]string{"› Ask Codex to do anything", ""}, test.footer...)
			if !screens.IsIdleAtEmptyComposer(rows) {
				t.Fatal("the empty composer was refused")
			}
			if screens.IsOpen(rows) {
				t.Fatal("the empty composer was mistaken for a picker or panel")
			}

			rows[0] = "› preserve this draft"
			if screens.ComposerEmpty(rows) || !screens.ComposerMatches(rows, "preserve this draft") {
				t.Fatal("the draft was lost or the footer was read as part of it")
			}
		})
	}

	for _, test := range []struct {
		name string
		rows []string
	}{
		{"missing model", []string{"", narrowHints}},
		{"missing hints", []string{"", model, "  next queue"}},
		{"short model and unknown row", []string{"", "  GPT-6.2 Sol medium · work · Status", "  extra text", narrowHints}},
		{"three rows with an invalid break", []string{"", "  GPT-6.2 Sol medium ·", "  averylongprojectname", "  the queue", "  ← for agents         ⚠ 3 · f2"}},
		{"multiline draft", []string{"", "continued draft", "", model, "  queue", narrowHints}},
		{"footer-shaped draft", []string{"", "  100% context left", model, wideHints}},
		{"picker", []string{"", "Select an agent", "  1. Main", narrowHints}},
		{"picker after a model row", []string{"", "  GPT-6.2 Sol medium · example-project · Inspect this", "  › 1. Main", narrowHints}},
		{"active turn", []string{"• Working (5s • esc to interrupt)", "", model, "  queue", narrowHints}},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows := append([]string{"› Ask Codex to do anything"}, test.rows...)
			if screens.IsIdleAtEmptyComposer(rows) {
				t.Fatal("the screen was accepted without proof of an idle empty composer")
			}
		})
	}
}

func TestCodexWarningFooterInterruptedStatusIsTorn(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, footer := range []struct {
		name string
		row  string
	}{
		{"bare warning", "                       ⚠ 3 · f2"},
		{"agent hint", "  ← for agents         ⚠ 3 · f2"},
		{"shortcut hint", "  ? for shortcuts  ⚠ 3 warnings · f2 to view"},
		{"agent and shortcut hints", "  ← for agents · ? for shortcuts          ⚠ 3 warnings · f2 to view"},
	} {
		for _, model := range []string{"  GPT-6.2 Sol medium ·", "  GPT-6.2 Sol medium"} {
			for _, prompt := range []string{"› /status", "› Ask Codex to do anything", "›"} {
				t.Run(footer.name+"/"+strings.TrimSpace(model)+"/"+prompt, func(t *testing.T) {
					rows := []string{prompt, "", model, "", "  the queue", footer.row, ""}
					if draft, isRead := screens.Draft(rows); isRead {
						t.Errorf("the interrupted status was read as a draft: %q", draft)
					}
					if !screens.IsTorn(rows) || screens.IsOpen(rows) {
						t.Error("the interrupted status must be torn")
					}
					if screens.IsIdleAtEmptyComposer(rows) || screens.TookCommand(rows, "/status") {
						t.Error("the interrupted status must not prove an empty composer or a completed command")
					}
				})
			}
		}
	}
}

// A composer that cannot be read, or one a startup dialog covers, proves no
// draft: only a readable composer showing text is refused, so a recoverable
// dialog or an unreadable footer is left to the delivery that answers it.
func TestAComposerHoldsTextOnlyWhenItProvesADraft(t *testing.T) {
	rule := strings.Repeat("─", 120)
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	for name, test := range map[string]struct {
		kind   Kind
		screen []string
		holds  bool
	}{
		"codex empty placeholder":             {Codex, []string{"• ok", "› Ask Codex to do anything", "  gpt-6-astra low · work"}, false},
		"codex text typed":                    {Codex, []string{"• ok", "› An unfinished user draft", "  gpt-6-astra low · work"}, true},
		"codex composer without its footer":   {Codex, []string{"› Ask Codex to do anything"}, false},
		"codex hook review over the composer": {Codex, []string{"Hooks need review", "2 hooks are new or changed", "› 1. Review hooks", "  2. Trust all and continue", "  3. Continue without trusting (hooks won't run)", "enter confirm / esc skip"}, false},
		"claude empty composer":               {Claude, []string{rule, "❯", rule, footer}, false},
		"claude draft":                        {Claude, []string{rule, "❯ scratch draft for composer proof", rule, footer}, true},
		"claude composer without its rules":   {Claude, []string{"❯ scratch draft", footer}, false},
		"pi empty editor":                     {Pi, []string{rule, "  ", rule, footer}, false},
		"pi text typed":                       {Pi, []string{rule, " run the tests ", rule, footer}, true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			holds := screens.ComposerHoldsText(test.screen)

			// Assert
			if holds != test.holds {
				t.Fatalf("ComposerHoldsText = %v, want %v", holds, test.holds)
			}
		})
	}
}

// Claude Code 2.1.288, captured in an isolated native terminal on 2026-10-03:
// the last two rules enclose the current composer, including collapsed paste.
func TestClaudesCapturedComposerReadsEmptyWithoutMistakingADraft(t *testing.T) {
	rule := strings.Repeat("─", 140)
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	screens, _ := NativeScreens(Claude)
	for name, test := range map[string]struct {
		screen []string
		empty  bool
	}{
		"empty":            {[]string{rule, "❯", rule, footer}, true},
		"cleared":          {[]string{rule, "❯\u00a0", rule, footer}, true},
		"ascii prompt":     {[]string{rule, ">\u00a0", rule, footer}, true},
		"draft":            {[]string{rule, "❯\u00a0scratch draft for composer proof", rule, footer}, false},
		"collapsed paste":  {[]string{rule, "❯\u00a0[Pasted text #1]", rule, footer}, false},
		"wrapped draft":    {[]string{rule, "❯", "  continued draft", rule, footer}, false},
		"old empty prompt": {[]string{rule, "❯", rule, "old reply", rule, "❯ draft", rule, footer}, false},
		"missing rule":     {[]string{"❯", rule, footer}, false},
		"unknown hint":     {[]string{rule, "❯ Try fix typecheck errors", rule, footer}, false},
		"no screen":        {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := screens.ComposerEmpty(test.screen); got != test.empty {
				t.Fatalf("ComposerEmpty = %v, want %v", got, test.empty)
			}
		})
	}
}

// Claude Code 2.1.314, live on 2026-10-30: while a message waits in its queue
// its empty prompt line shows a hint, whole from 34 columns up and cut under an
// ellipsis below that, which is nothing anyone typed. Words that only start or
// end like that hint are a draft, and go unsent.
func TestClaudesQueuedHintReadsEmptyWithoutMistakingADraft(t *testing.T) {
	rule := strings.Repeat("─", 33)
	footer := "  ⏵⏵ auto mode on (shift+tab to"
	screens, _ := NativeScreens(Claude)
	for name, test := range map[string]struct {
		rows  []string
		empty bool
	}{
		"whole":                     {[]string{"❯ Press up to edit queued messages"}, true},
		"cut at 33 columns":         {[]string{"❯ Press up to edit queued messag…"}, true},
		"cut at 32 columns":         {[]string{"❯ Press up to edit queued messa…"}, true},
		"cut at 27 columns":         {[]string{"❯ Press up to edit queued …"}, true},
		"ascii prompt":              {[]string{"> Press up to edit queued messages"}, true},
		"draft after the hint":      {[]string{"❯ Press up to edit queued messages and retry"}, false},
		"draft before the hint":     {[]string{"❯ Now Press up to edit queued messages"}, false},
		"draft that starts as it":   {[]string{"❯ Press up to edit the file"}, false},
		"draft of its first words":  {[]string{"❯ Press up to edit queued"}, false},
		"draft with its own ending": {[]string{"❯ Press up to edit the file…"}, false},
		"draft of an ellipsis":      {[]string{"❯ …"}, false},
		"hint over more rows":       {[]string{"❯ Press up to edit queued messages", "  continued draft"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screen := append(append([]string{"* Billowing… (2s · ↓ 9 tokens)", rule}, test.rows...), rule, footer)

			// Act
			empty, holds := screens.ComposerEmpty(screen), screens.ComposerHoldsText(screen)

			// Assert
			if empty != test.empty || holds == test.empty {
				t.Fatalf("ComposerEmpty = %v, ComposerHoldsText = %v; want empty %v", empty, holds, test.empty)
			}
		})
	}
}

// Claude Code 2.1.331, live on 2026-11-24 when the network dropped: a turn
// that ends on an API error leaves a hint in the empty prompt line under it,
// one of the three its build holds for the error's kind, which is nothing
// anyone typed. Read as words never sent, it had goblins send, goblins answer
// and the board's modern view refuse to type into about 17 goblins (#2862).
func TestClaudesAPIErrorHintsReadEmptyWithoutMistakingADraft(t *testing.T) {
	rule := strings.Repeat("─", 120)
	status := strings.Repeat(" ", 80) + "× Auto-update failed · Run claude doctor"
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← 2 agents"
	screens, _ := NativeScreens(Claude)
	for name, test := range map[string]struct {
		prompt string
		empty  bool
	}{
		"resend hint":                 {"> Resend your message to try again", true},
		"resend hint after its glyph": {"❯\u00a0Resend your message to try again", true},
		"resend hint cut short":       {"> Resend your message to t…", true},
		"once fixed hint":             {"> Once fixed, resend your message", true},
		"rewind hint":                 {"> Run /rewind to go back", true},
		"draft after the hint":        {"> Resend your message to try again now", false},
		"draft that starts as it":     {"> Resend your message", false},
		"draft that only ends as it":  {"> Please Resend your message to try again", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: the screen a goblin's terminal ended on, captured in
			// the supervisor's wake for it.
			screen := []string{"● Reading the tests to place a red regression test.", "  Read 5 files, ran 5 shell commands", "", "● API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)", "", status, rule, test.prompt, rule, footer}

			// Act
			empty, holds := screens.ComposerEmpty(screen), screens.ComposerHoldsText(screen)

			// Assert
			if empty != test.empty || holds == test.empty {
				t.Fatalf("ComposerEmpty = %v, ComposerHoldsText = %v; want empty %v", empty, holds, test.empty)
			}
			if test.empty && !screens.IsIdleAtEmptyComposer(screen) {
				t.Fatal("IsIdleAtEmptyComposer = false, want the goblin idle at an empty prompt line")
			}
		})
	}
}

// Claude Code 2.1.328, live on 2026-11-19: its prompt line holds a no-break
// space after its glyph before the words typed on it, as its empty prompt line
// does, so the board read a line that held only its own words as words it
// never typed and refused to submit them (#2776).
func TestClaudesPromptLineAfterANoBreakSpaceReadsAsTheWordsItHolds(t *testing.T) {
	rule := strings.Repeat("─", 120)
	footer := "  ⏵⏵ auto mode on (shift+tab to cycle)"
	screens, _ := NativeScreens(Claude)
	for name, test := range map[string]struct {
		rows  []string
		typed string
		draft string
		isOwn bool
	}{
		"captured words":        {[]string{"❯\u00a0first words"}, "first words", "firstwords", true},
		"ascii prompt":          {[]string{">\u00a0first words"}, "first words", "firstwords", true},
		"words over two rows":   {[]string{"❯\u00a0check the tests", "  and rebase"}, "check the tests and rebase", "checkthetestsandrebase", true},
		"a paste":               {[]string{"❯\u00a0[Pasted text #1 +3 lines]"}, "stop\nand\nrebase\nnow", "[Pastedtext#1+3lines]", true},
		"his words beside them": {[]string{"❯\u00a0first words and his"}, "first words", "firstwordsandhis", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screen := append(append([]string{"✻ Flambéing… (0s · ↓ 2 tokens)", rule}, test.rows...), rule, footer)

			// Act
			draft, isRead := screens.Draft(screen)
			isOwn := screens.ComposerHoldsPartOf(screen, test.typed)

			// Assert
			if !isRead || draft != test.draft || isOwn != test.isOwn {
				t.Errorf("Draft = %q, %v and ComposerHoldsPartOf = %v; want %q and %v", draft, isRead, isOwn, test.draft, test.isOwn)
			}
		})
	}
}

// Claude Code 2.1.322, live on 2026-11-10: Up at the empty prompt line that
// shows its queue's hint takes every queued line back onto that line, and at
// one that shows none it recalls an earlier prompt instead. The board presses
// it only where the hint shows, and never for a harness that has no such key
// (#2332).
func TestOnlyAnEmptyPromptLineThatShowsItsQueuesHintOffersTheQueueBack(t *testing.T) {
	rule := strings.Repeat("─", 40)
	for name, test := range map[string]struct {
		kind   Kind
		prompt string
		want   bool
	}{
		"Claude Code's hint":             {Claude, "❯ Press up to edit queued messages", true},
		"Claude Code's hint cut short":   {Claude, "❯ Press up to edit queued …", true},
		"Claude Code's bare prompt line": {Claude, "❯ ", false},
		"Claude Code's draft":            {Claude, "❯ Press up to edit the file", false},
		"Codex, which has no such key":   {Codex, "› Ask Codex to do anything", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)
			screen := []string{"* Billowing… (2s · ↓ 9 tokens)", rule, test.prompt, rule, "  ⏵⏵ auto mode on (shift+tab to cycle)"}

			// Act
			offers := screens.OffersQueue(screen)

			// Assert
			if offers != test.want {
				t.Fatalf("OffersQueue = %v, want %v", offers, test.want)
			}
		})
	}
}

// pi 1.4.0, live on 2026-11-18 (#2340): while lines wait in its queue it
// draws each as "Steering: <line>" over a row "↳ Alt+Q to edit all queued
// messages", above its editor and cut under "..." in a narrow terminal, and
// Alt+Q puts every one of them back in the editor without ending the turn.
// The board presses it only while that row is the last one above the empty
// editor that is not blank.
func TestPisQueueIsOfferedByTheHintOverItsEmptyEditor(t *testing.T) {
	rule := strings.Repeat("─", 40)
	for name, test := range map[string]struct {
		above, editor []string
		want          bool
	}{
		"its hint over its empty editor":     {[]string{" Steering: first queued line", " Steering: second queued line", " ↳ Alt+Q to edit all queued messages", ""}, []string{""}, true},
		"its hint cut at 30 columns":         {[]string{" Steering: first queued line", " ↳ Alt+Q to edit all queue... ", ""}, []string{""}, true},
		"no queue":                           {[]string{" word0 word1 word2", ""}, []string{""}, false},
		"its hint over a draft of his":       {[]string{" Steering: first queued line", " ↳ Alt+Q to edit all queued messages", ""}, []string{"a draft of his"}, false},
		"its words quoted higher up":         {[]string{" ↳ Alt+Q to edit all queued messages", " word0 word1 word2", ""}, []string{""}, false},
		"a draft that starts as its hint":    {[]string{" ↳ Alt+Q to edit all of them", ""}, []string{""}, false},
		"words that only end as its hint do": {[]string{" Now ↳ Alt+Q to edit all queued messages", ""}, []string{""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(Pi)
			screen := slices.Concat([]string{" HOLD-TURN start", ""}, test.above, []string{"── ⠹ Working " + rule}, test.editor, []string{rule, `~\work\task`, "0.7%/200k (auto)                    fake-model"})

			// Act
			offers := screens.OffersQueue(screen)

			// Assert
			if offers != test.want {
				t.Fatalf("OffersQueue = %v, want %v", offers, test.want)
			}
		})
	}
}

// pi-tui 1.4.0's editor shows at most 30% of its terminal's rows, and no
// fewer than five (Editor.render): 12 of a 40-row terminal and five of a
// 10-row one. It wraps a line wider than its rules less the column its cursor
// keeps, 79 of 80, between words, a CJK character two columns wide, and takes
// a tab as four spaces (Editor.setText). pi's Alt+Q puts the lines its queue
// holds there an empty row between each two, and the board reads back only
// the rows that show, so it takes the queue back only where every one would
// (#2340).
func TestPisQueueFitsItsEditorOnlyWhereEveryRowAltQPutsThereShows(t *testing.T) {
	short := []string{"queued line 1", "queued line 2", "queued line 3", "queued line 4", "queued line 5", "queued line 6", "queued line 7"}
	for name, test := range map[string]struct {
		rows   int
		queued []string
		want   bool
	}{
		"three short lines, in five rows":                        {40, short[:3], true},
		"six short lines, in eleven rows":                        {40, short[:6], true},
		"seven short lines, in thirteen rows":                    {40, short, false},
		"three short lines, in the five a 10-row terminal shows": {10, short[:3], true},
		"a line of 200 characters, in three rows":                {40, []string{strings.Repeat("word ", 40)}, true},
		"a line of 1,200 characters, in sixteen rows":            {40, []string{strings.Repeat("word ", 240)}, false},
		"five lines of 60 CJK characters, in fourteen rows":      {40, slices.Repeat([]string{strings.Repeat("漢", 60)}, 5), false},
		"six lines a tab makes wider than a row, in 17 rows":     {40, slices.Repeat([]string{"\t" + strings.Repeat("x", 76)}, 6), false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(Pi)
			rule := strings.Repeat("─", 80)
			screen := []string{" HOLD-TURN start", "", " Steering: queued line 1", " ↳ Alt+Q to edit all queued messages", "", "── ⠹ Working " + strings.Repeat("─", 67), "", rule, `~\work\task`, "0.7%/200k (auto)"}
			screen = append(screen, make([]string, test.rows-len(screen))...)

			// Act
			fits := screens.QueueFits(screen, test.queued)

			// Assert
			if fits != test.want {
				t.Fatalf("QueueFits = %v, want %v", fits, test.want)
			}
		})
	}
}

// Claude Code that takes the Enter ending typed text as a new line leaves the
// text in its composer over the empty row that Enter added, as a resumed
// goblin's was on a loaded machine on 2026-10-20. Text that shows over no new
// row may still wait on an Enter not taken yet, so it never reads as one taken
// as a new line, and nor does an empty row the composer showed as the Enter
// was pressed (#1232).
func TestAnEnterReadsTakenAsANewLineOnlyByTheEmptyRowItAdded(t *testing.T) {
	rule := strings.Repeat("─", 120)
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	typed := []string{rule, "> run the tests", rule, footer}
	for name, test := range map[string]struct {
		kind            Kind
		atPress, screen []string
		isNewLine       bool
	}{
		"a new empty row under the text":     {Claude, typed, []string{rule, "> run the tests", "  ", rule, footer}, true},
		"a second new empty row":             {Claude, []string{rule, "> run the tests", "  ", rule, footer}, []string{rule, "> run the tests", "  ", " ", rule, footer}, true},
		"the Enter not taken yet":            {Claude, typed, typed, false},
		"an empty row there at the press":    {Claude, []string{rule, "> run the tests", "  ", rule, footer}, []string{rule, "> run the tests", "  ", rule, footer}, false},
		"the composer cleared by the submit": {Claude, typed, []string{"> run the tests", "", rule, ">", rule, footer}, false},
		"only empty rows":                    {Pi, []string{rule, "run the tests", rule, footer}, []string{rule, "", "", rule, footer}, false},
		"no composer read at the press":      {Claude, nil, []string{rule, "> run the tests", "  ", rule, footer}, false},
		"no composer read now":               {Claude, typed, []string{"> run the tests", "  ", footer}, false},
		"a composer that is not ruled":       {Codex, []string{"› run the tests"}, []string{"› run the tests", ""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			isNewLine := screens.TookEnterAsNewLine(test.atPress, test.screen)

			// Assert
			if isNewLine != test.isNewLine {
				t.Fatalf("TookEnterAsNewLine = %v, want %v", isNewLine, test.isNewLine)
			}
		})
	}
}

func TestCodexModelOnlyFooterBoundsTheCurrentComposer(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	instruction := "Continue the unfinished work."
	for _, draft := range []string{"Ask Codex to do anything", instruction, instruction + " extra retained text"} {
		rows := []string{"\u203a " + draft, "", "  gpt-6.1-sol high", ""}
		if screens.ComposerEmpty(rows) != (draft == "Ask Codex to do anything") || screens.ComposerMatches(rows, instruction) != (draft == instruction) {
			t.Errorf("model-only footer obscured the current draft %q", draft)
		}
	}
	for _, draft := range []string{"Ask Codex to do anything", instruction} {
		rows := []string{"\u203a " + draft, "", "  gpt-6.1-sol high", "extra retained text", "", "100% context left"}
		if screens.ComposerEmpty(rows) || screens.ComposerMatches(rows, instruction) {
			t.Errorf("model-only footer quoted in draft %q hides additional text", draft)
		}
	}
}

func TestCodexTrustMenuBlocksARetainedDraft(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, prompt := range []struct {
		title, option, other, footer string
	}{
		{"Do you trust the contents of this directory?", "\u203a 1. Yes, continue", "  2. No, quit", "Press enter to continue"},
		{"Trust this folder? Codex can read, edit, and run files here.", "\u203a 1. Trust and continue", "  2. Quit", "enter continue · esc quit"},
	} {
		for _, draft := range []string{"Ask Codex to do anything", "Overlord: Reply received"} {
			rows := []string{prompt.title, prompt.option, prompt.other, "", prompt.footer}
			if _, isShown := screens.Dialog(rows); !isShown {
				t.Errorf("trust menu hiding %q is not recognized", draft)
			}
			if screens.IsReady(rows) || screens.ComposerEmpty(rows) || screens.ComposerMatches(rows, draft) {
				t.Errorf("trust menu hiding %q permits composer input", draft)
			}
		}
	}
}

func TestCodexTrustHistoryDoesNotBecomeTheCurrentDialog(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, menu := range []struct {
		name, title, accept, other, footer string
	}{
		{"directory", "Do you trust the contents of this directory?", "1. Yes, continue", "2. No, quit", "Press enter to continue"},
		{"folder", "Trust this folder?", "1. Trust and continue", "2. Quit", "enter continue · esc quit"},
	} {
		for _, footer := range []string{"100% context left", "gpt-6.1-sol high"} {
			for _, draft := range []string{menu.accept, menu.accept + " with more retained text", "1. Inspect the failing test"} {
				t.Run(menu.name+"/"+footer+"/"+draft, func(t *testing.T) {
					rows := []string{menu.title, "", "› " + draft, footer}
					if dialog, isShown := screens.Dialog(rows); isShown {
						t.Errorf("current draft is misread as %s", dialog.Name)
					}
					if screens.ComposerEmpty(rows) || !screens.ComposerMatches(rows, draft) {
						t.Error("quoted title changed the complete retained draft")
					}
				})
			}
			for _, history := range [][]string{
				{menu.title, "› " + menu.accept},
				{menu.title, "› 1. Inspect the failing test"},
				{menu.title, "› " + menu.accept, "  " + menu.other, "", menu.footer},
			} {
				rows := append(append([]string{}, history...), "", "› Ask Codex to do anything", footer)
				if dialog, isShown := screens.Dialog(rows); isShown {
					t.Errorf("%s: history above an idle composer is misread as %s: %q", menu.name, dialog.Name, rows)
				}
				if !screens.IsReady(rows) || !screens.ComposerEmpty(rows) {
					t.Errorf("%s: quoted menu blocks the idle composer: %q", menu.name, rows)
				}
			}
		}
	}
}

func TestCodexHookHistoryDoesNotBecomeTheCurrentDialog(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, footer := range []string{"", "Press enter to confirm or esc to go back", "enter confirm / esc skip", "enter confirm · esc skip"} {
		for _, draft := range []string{"3. Continue without trusting", "3. Continue without trusting with more retained text", "1. Inspect the failing test"} {
			t.Run(footer+"/"+draft, func(t *testing.T) {
				rows := []string{"Hooks need review"}
				if footer != "" {
					rows = append(rows, "1 hook is new or changed", "1. Review hooks", "2. Trust all and continue", "3. Continue without trusting (hooks won't run)", "", footer)
				}
				rows = append(rows, "", "› "+draft, "gpt-6.1-sol high")
				if dialog, isShown := screens.Dialog(rows); isShown {
					t.Errorf("current draft is misread as %s", dialog.Name)
				}
				if screens.ComposerEmpty(rows) || !screens.ComposerMatches(rows, draft) {
					t.Error("hook history changed the complete retained draft")
				}
				if footer != "" {
					rows[2] = "› 1. Review hooks"
					if dialog, isShown := screens.Dialog(rows); isShown {
						t.Errorf("quoted menu focus blocks the current draft as %s", dialog.Name)
					}
				}
			})
		}
	}
}

func TestCodexHookMenusKeepTheirSafeAnswerAndFocus(t *testing.T) {
	screens, _ := NativeScreens(Codex)
	for _, footer := range []string{"Press enter to confirm or esc to go back", "enter confirm / esc skip", "enter confirm · esc skip"} {
		for _, summary := range []string{"1 hook is new or changed", "2 hooks are new or changed"} {
			for focus := range 3 {
				t.Run(footer+"/"+summary+"/"+string(rune('1'+focus)), func(t *testing.T) {
					options := []string{"1. Review hooks", "2. Trust all and continue", "3. Continue without trusting (hooks won't run)"}
					rows := []string{"› Earlier quoted input", "enter confirm / esc skip", "", "Hooks need review", summary, ""}
					for index, option := range options {
						prefix := "  "
						if index == focus {
							prefix = "› "
						}
						rows = append(rows, prefix+option)
					}
					rows = append(rows, "", footer, "")
					dialog, isShown := screens.Dialog(rows)
					if !isShown {
						t.Fatal("genuine hook menu is not recognized")
					}
					if focused, ok := dialog.Focused(rows); !ok || focused != options[focus] {
						t.Errorf("focused = %q, %v; want the active menu option %q", focused, ok, options[focus])
					}
					if dialog.EscapeHint == "" {
						for index, option := range options {
							if dialog.Chosen(option) != (index == 2) {
								t.Errorf("chosen %q = %v; want only continue without trusting", option, dialog.Chosen(option))
							}
						}
					} else if dialog.EscapeHint != footer {
						t.Errorf("escape hint = %q, want %q", dialog.EscapeHint, footer)
					}
					if dialog.Summary == nil || dialog.Summary.FindString(strings.Join(rows, "\n")) != summary {
						t.Errorf("untrusted hook summary does not match %q", summary)
					}
					if screens.IsReady(rows) || screens.ComposerEmpty(rows) || screens.ComposerMatches(rows, options[focus]) {
						t.Error("genuine hook menu permits composer input")
					}
				})
			}
		}
	}
}

// pi collapses a long burst typed into its editor into a paste marker and
// holds the text itself, as Claude Code and Codex do, so a steer or a wake
// line long enough to collapse still reads as shown in the composer. The
// marker was read off pi's own editor: "[paste #1 +12 lines]" or
// "[paste #1 1200 chars]".
func TestAPiComposerShowsACollapsedPaste(t *testing.T) {
	rule := strings.Repeat("─", 80)
	footer := "↑8.4k ↓357 R15k CH91.8% $0.001 0.8%/1.0M (auto)"
	screens, _ := NativeScreens(Pi)
	typed := "CEO: fix the monitor's turn reading. " + strings.Repeat("and check the family tree too. ", 40)
	for name, test := range map[string]struct {
		screen []string
		shows  bool
	}{
		"lines pasted":  {[]string{rule, "[paste #1 +12 lines]", rule, footer}, true},
		"chars pasted":  {[]string{rule, "[paste #1 1200 chars]", rule, footer}, true},
		"nothing typed": {[]string{rule, "", rule, footer}, false},
		"another draft": {[]string{rule, "[paste #2 +3 lines]", rule, footer}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if shows := screens.Shows(test.screen, typed); shows != test.shows {
				t.Fatalf("Shows = %v, want %v", shows, test.shows)
			}
		})
	}
}

// The board shows beside its dither the words a harness's turn row says it is
// doing (the Overlord, 2026-10-28: "also have words that appear next to dither
// all the whimsical verbs claude whilst working uses"), without the spinner,
// the timer or the interrupt hint, and nothing while no turn shows.
func TestWorkingWordsAreTheTurnRowsOwnWords(t *testing.T) {
	for _, test := range []struct {
		name  string
		kind  Kind
		rows  []string
		words string
	}{
		{"a claude verb", Claude, []string{"✻ Cogitating… (12s · ↓ 3.2k tokens · esc to interrupt)", "", "❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, "Cogitating"},
		{"a claude verb on another frame", Claude, []string{"* Sautéing… (2m 3s · esc to interrupt)", "", "❯"}, "Sautéing"},
		{"a codex turn", Codex, []string{"• Working (5s • esc to interrupt)", "› ", "100% context left"}, "Working"},
		{"a codex step heading", Codex, []string{"◦ Exploring the tests (41s • esc to interrupt)", "› ", "100% context left"}, "Exploring the tests"},
		{"a pi turn", Pi, []string{"── ⠸ Working ──", "", "0.8%/1.0M (auto)"}, "Working"},
		{"a claude composer with no turn", Claude, []string{"❯", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"}, ""},
		{"a codex composer with no turn", Codex, []string{"› Ask Codex to do anything", "100% context left"}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			words := screens.WorkingWords(test.rows)

			// Assert
			if words != test.words {
				t.Errorf("WorkingWords(%q) = %q, want %q", test.rows, words, test.words)
			}
		})
	}
}

// A long heading Codex names its step by is cut to one short phrase.
func TestWorkingWordsCutALongHeading(t *testing.T) {
	// Arrange
	screens, _ := NativeScreens(Codex)
	heading := strings.Repeat("Reading every handler ", 6)

	// Act
	words := screens.WorkingWords([]string{"• " + heading + "(5s • esc to interrupt)", "› ", "100% context left"})

	// Assert
	if runes := []rune(words); len(runes) != workingWordsMax+1 || !strings.HasSuffix(words, "…") || !strings.HasPrefix(heading, strings.TrimSuffix(words, "…")) {
		t.Errorf("WorkingWords cut %q to %q, want its first %d characters and an ellipsis", heading, words, workingWordsMax)
	}
}

// Codex 0.160.0 lists its skills while the text before its cursor ends in a $
// word and takes an Enter then as a pick from that list, so text typed into it
// that ends in one ends with a space; Claude Code and pi submit on that Enter.
func TestSubmittableEndsATrailingMentionWithASpaceOnlyForCodex(t *testing.T) {
	for _, test := range []struct {
		kind       Kind
		text, want string
	}{
		{Codex, "$alpha-notes", "$alpha-notes "},
		{Codex, "use $alpha-notes", "use $alpha-notes "},
		{Codex, "$alpha-notes ", "$alpha-notes "},
		{Codex, "costs a$b", "costs a$b"},
		{Codex, "plain words", "plain words"},
		{Codex, "", ""},
		{Claude, "use $alpha-notes", "use $alpha-notes"},
		{Pi, "use $alpha-notes", "use $alpha-notes"},
	} {
		t.Run(string(test.kind)+" "+test.text, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			typed := screens.Submittable(test.text)

			// Assert
			if typed != test.want {
				t.Errorf("Submittable(%q) = %q, want %q", test.text, typed, test.want)
			}
		})
	}
}

// A slash command a harness runs itself starts no turn, so its leaving the
// input line, the composer empty or the command's own panel open, is the
// harness taking it, for each harness (#2193). Text still in the composer, a
// startup dialog over it, or a screen nothing reads is not.
func TestASubmittedCommandIsTakenOnceItLeavesTheInputLine(t *testing.T) {
	rule := strings.Repeat("─", 40)
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	piFooter := "↑7.8k ↓895 R31k CH94.9% $0.003 0.8%/1.0M (auto)"
	picker := []string{"● Done. The branch is pushed.", "", " Select model", " Switch between Claude models.", "", " ❯ 1. Default (recommended)", "   2. Sonnet", "", " Enter to confirm · Esc to exit"}
	for name, test := range map[string]struct {
		kind    Kind
		command string
		screen  []string
		took    bool
	}{
		"claude back at an empty composer":     {Claude, "/remote-control", append([]string{"● Done.", "", "/remote-control is active · Continue here, on your phone"}, rule, "❯ ", rule, footer), true},
		"claude with the command's picker":     {Claude, "/model", picker, true},
		"claude with the command unsent":       {Claude, "/remote-control", append([]string{"● Done."}, rule, "❯ /remote-control", rule, footer), false},
		"codex back at its placeholder":        {Codex, "/status", []string{"• ok", "› Ask Codex to do anything", "  gpt-6-astra low · work"}, true},
		"codex with a torn warning footer":     {Codex, "/status", []string{"› Ask Codex to do anything", "", "  ← for agents         ⚠ 3 · f2"}, false},
		"codex with a complete warning footer": {Codex, "/status", []string{"› Ask Codex to do anything", "", "  GPT-6.2 Sol medium ·", "  averylongprojectname", "  ← for agents         ⚠ 3 · f2"}, true},
		"codex with the command unsent":        {Codex, "/status", []string{"• ok", "› /status", "  gpt-6-astra low · work"}, false},
		"codex under its folder trust":         {Codex, "/status", []string{"> You are in this folder", "  Do you trust the contents of this directory?", "› 1. Yes, continue", "  2. No, quit", "  Press enter to continue"}, false},
		"pi back at an empty editor":           {Pi, "/session", []string{"Session info", rule, "  ", rule, piFooter}, true},
		"pi with the command unsent":           {Pi, "/session", []string{"Done.", rule, " /session ", rule, piFooter}, false},
		"a harness whose screens it cannot":    {Kind("other"), "/status", []string{"› "}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(test.kind)

			// Act
			took := screens.TookCommand(test.screen, test.command)

			// Assert
			if took != test.took {
				t.Errorf("TookCommand(%q, %q) = %v, want %v", test.screen, test.command, took, test.took)
			}
		})
	}
}

// A read that joins two frames as Claude Code redraws, two rules with no
// prompt line between them, is torn, while a screen whose composer, dialog or
// panel can be read is not, though it shows the prompt line twice (#2635,
// #2978).
func TestAScreenIsTornOnlyWhenNothingOnItCanBeRead(t *testing.T) {
	rule := strings.Repeat("─", 80)
	footer := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	words := "❯ please run /ship"
	for name, test := range map[string]struct {
		screen []string
		isTorn bool
	}{
		"its prompt line read as a rule": {[]string{"✽ Pondering… (esc to interrupt)", rule, rule, rule, footer}, true},
		"a blank screen":                 {[]string{"", "", ""}, true},
		"its composer drawn":             {[]string{"✽ Pondering… (esc to interrupt)", rule, words, rule, footer}, false},
		"its prompt line read twice":     {[]string{rule, words, words, rule, footer}, false},
		"a permission dialog":            {[]string{"● Write(nine.txt)", " Do you want to create nine.txt?", " ❯ 1. Yes", "   2. No"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			screens, _ := NativeScreens(Claude)

			// Act
			isTorn := screens.IsTorn(test.screen)

			// Assert
			if isTorn != test.isTorn {
				t.Fatalf("IsTorn(%q) = %v, want %v", test.screen, isTorn, test.isTorn)
			}
		})
	}
}
