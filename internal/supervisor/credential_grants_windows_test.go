package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

func TestTaskCredentialSaveGrantsOnlyItsRequestingTask(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	s.Options.Credentials = auth.OpenStore
	t.Cleanup(s.credentialWork.Wait)
	meta, err := state.ReadTaskMeta(stateDir, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	bystander := meta
	bystander.ID = "task-2"
	bystander.TaskTmp = t.TempDir()
	if err := state.WriteTaskMeta(stateDir, bystander); err != nil {
		t.Fatal(err)
	}
	meta = makeNative(t, stateDir, meta.ID)
	s.Options.CEO = &CEOConnection{State: stateDir}
	previousSender := typeIntoGoblin
	var notices []string
	typeIntoGoblin = func(_ context.Context, directory string, task state.TaskMeta, line string, _, _, _ bool) error {
		if directory != stateDir || task.ID != meta.ID || task.SpawnGen != meta.SpawnGen {
			t.Error("the re-source notice targeted another task generation")
		}
		notices = append(notices, line)
		return nil
	}
	t.Cleanup(func() { s.credentialWork.Wait(); typeIntoGoblin = previousSender })
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "goblin", Identity: goblinIdentity(meta), Task: meta.ID, Project: "work", Names: []string{"SAMPLE_TOKEN"}, Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}
	value := newCanary(t)
	body, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{"SAMPLE_TOKEN": value}})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)
	s.credentialWork.Wait()

	// Assert
	after, err := state.ReadTaskMeta(stateDir, meta.ID)
	if code != http.StatusOK || err != nil || !slices.Equal(after.Credentials, []string{"other", "sample"}) {
		t.Fatalf("save = %d, grants %v (%v)", code, after.Credentials, err)
	}
	script, err := os.ReadFile(filepath.Join(meta.TaskTmp, state.AuthScriptName))
	if err != nil || !strings.Contains(string(script), value) {
		t.Fatal("the requesting task's auth script does not carry the saved value")
	}
	other, err := state.ReadTaskMeta(stateDir, bystander.ID)
	if err != nil || !slices.Equal(other.Credentials, []string{"other"}) {
		t.Fatal("the bystander's grants changed")
	}
	if _, err := os.Stat(filepath.Join(bystander.TaskTmp, state.AuthScriptName)); !os.IsNotExist(err) {
		t.Fatal("the bystander's script changed")
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "re-source "+filepath.Join(meta.TaskTmp, state.AuthScriptName)) {
		t.Fatal("the requesting goblin was not told to re-source")
	}
	pending, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	log, err := state.TailStatus(stateDir, meta.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(response+string(encoded)+strings.Join(log, "\n")+strings.Join(notices, "\n"), value) {
		t.Fatal("the value escaped into a response or wake")
	}
}

// A save of one key on a two-key card tells the goblin the key it saved and
// the one the card still asks for, so it never reads a value held from before
// as the new one; the save of the last tells it that one and nothing still
// asked (#3029).
func TestTaskCredentialGrantNoticeNamesEachKeySavedAndEachStillAsked(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	s.Options.Credentials = auth.OpenStore
	meta := makeNative(t, stateDir, "task-1")
	s.Options.CEO = &CEOConnection{State: stateDir}
	previousSender := typeIntoGoblin
	var notices []string
	typeIntoGoblin = func(_ context.Context, _ string, _ state.TaskMeta, line string, _, _, _ bool) error {
		notices = append(notices, line)
		return nil
	}
	t.Cleanup(func() { s.credentialWork.Wait(); typeIntoGoblin = previousSender })
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "goblin", Identity: goblinIdentity(meta), Task: meta.ID, Project: "work", Names: []string{"SAMPLE_TOKEN", "OTHER_TOKEN"}, Why: "Read the test services"})
	if err != nil {
		t.Fatal(err)
	}
	var codes []int
	var states []string

	// Act
	for _, name := range []string{"SAMPLE_TOKEN", "OTHER_TOKEN"} {
		body, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{name: newCanary(t)}})
		if err != nil {
			t.Fatal(err)
		}
		code, _ := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)
		s.credentialWork.Wait()
		closed, _ := s.Store.credential(card.ID)
		codes, states = append(codes, code), append(states, closed.State)
	}

	// Assert
	if !slices.Equal(codes, []int{http.StatusOK, http.StatusOK}) || !slices.Equal(states, []string{"open", "saved"}) {
		t.Fatalf("saves = %v, card states %v, want both taken and the card open until the second", codes, states)
	}
	if len(notices) != 2 || !strings.Contains(notices[0], "SAMPLE_TOKEN saved on card "+card.ID+"; the card still asks for OTHER_TOKEN") || !strings.Contains(notices[1], "OTHER_TOKEN saved on card "+card.ID) || strings.Contains(notices[1], "still asks") {
		t.Fatalf("notices = %q, want each to name the key saved and the first the key still asked for", notices)
	}
}

// A goblin's two-key card whose other key was stored outside it after filing
// tells the goblin, on the save that closes it, that nothing is still asked:
// its notice reads the listing that save took, not the one the board kept.
func TestTaskCredentialGrantNoticeCountsAKeyStoredOutsideTheCard(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	s.Options.Credentials = auth.OpenStore
	meta := makeNative(t, stateDir, "task-1")
	s.Options.CEO = &CEOConnection{State: stateDir}
	previousSender := typeIntoGoblin
	var notices []string
	typeIntoGoblin = func(_ context.Context, _ string, _ state.TaskMeta, line string, _, _, _ bool) error {
		notices = append(notices, line)
		return nil
	}
	t.Cleanup(func() { s.credentialWork.Wait(); typeIntoGoblin = previousSender })
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "goblin", Identity: goblinIdentity(meta), Task: meta.ID, Project: "work", Names: []string{"SAMPLE_TOKEN", "OTHER_TOKEN"}, Why: "Read the test services"})
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Key{Project: "work", Name: "OTHER_TOKEN"}, newCanary(t)); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{"SAMPLE_TOKEN": newCanary(t)}})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)
	s.credentialWork.Wait()

	// Assert
	if closed, _ := s.Store.credential(card.ID); code != http.StatusOK || closed.State != "saved" {
		t.Fatalf("save = %d %s, card %s, want it taken and the card closed", code, response, closed.State)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "SAMPLE_TOKEN saved on card "+card.ID) || strings.Contains(notices[0], "still asks") {
		t.Fatalf("notices = %q, want one naming the key saved and nothing still asked", notices)
	}
}

// A goblin's card closed because every key it asks for was stored outside it
// grants its task no service, and the CEO is told so with the command that
// grants the services reading those keys, or a placeholder when none does.
func TestTaskCredentialCardClosedByKeysStoredOutsideItTellsTheCEONoServiceWasGranted(t *testing.T) {
	for _, test := range []struct {
		name  string
		names []string
		grant string
	}{
		{name: "keys the project's services read", names: []string{"SAMPLE_TOKEN", "OTHER_TOKEN"}, grant: "goblins auth grant task-1 sample other"},
		{name: "keys no service declares", names: []string{"DEPLOY_TOKEN", "BUILD_TOKEN"}, grant: "goblins auth grant task-1 <service>"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, stateDir, _ := grantBoard(t)
			asOverlordsBoard(s)
			s.Options.Credentials = auth.OpenStore
			meta := makeNative(t, stateDir, "task-1")
			s.Options.CEO = &CEOConnection{State: stateDir}
			t.Cleanup(s.credentialWork.Wait)
			card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "goblin", Identity: goblinIdentity(meta), Task: meta.ID, Project: "work", Names: test.names, Why: "Read the test services"})
			if err != nil {
				t.Fatal(err)
			}
			store, err := auth.OpenStore()
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range card.Names {
				if err := store.Set(auth.Key{Project: "work", Name: name}, newCanary(t)); err != nil {
					t.Fatal(err)
				}
			}
			body, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{test.names[0]: newCanary(t)}})
			if err != nil {
				t.Fatal(err)
			}

			// Act
			code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)
			s.credentialWork.Wait()

			// Assert
			if closed, _ := s.Store.credential(card.ID); code != http.StatusConflict || closed.State != "saved" {
				t.Fatalf("save = %d %s, card %s, want it refused and the card closed as saved", code, response, closed.State)
			}
			pending, err := wake.Pending(stateDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(pending) != 1 || !strings.Contains(pending[0].Detail, "outside its card") || !strings.Contains(pending[0].Detail, "the keys stored outside it granted task-1 no service") || !strings.Contains(pending[0].Detail, test.grant) {
				t.Fatalf("wakes = %+v, want one telling the CEO no service was granted and giving %s", pending, test.grant)
			}
		})
	}
}

// A goblin's card with one key saved on it, which granted its service, and the
// other stored outside it closes on the next save, and the CEO's notice says
// only the key stored outside it granted the task nothing.
func TestTaskCredentialCardPartlySavedAndClosedOutsideItNamesOnlyTheKeyStoredOutside(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	s.Options.Credentials = auth.OpenStore
	meta := makeNative(t, stateDir, "task-1")
	s.Options.CEO = &CEOConnection{State: stateDir}
	previousSender := typeIntoGoblin
	typeIntoGoblin = func(context.Context, string, state.TaskMeta, string, bool, bool, bool) error { return nil }
	t.Cleanup(func() { s.credentialWork.Wait(); typeIntoGoblin = previousSender })
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "goblin", Identity: goblinIdentity(meta), Task: meta.ID, Project: "work", Names: []string{"SAMPLE_TOKEN", "OTHER_TOKEN"}, Why: "Read the test services"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{"SAMPLE_TOKEN": newCanary(t)}})
	if err != nil {
		t.Fatal(err)
	}
	if code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(first), nil); code != http.StatusOK {
		t.Fatalf("first save = %d %s, want it taken", code, response)
	}
	s.credentialWork.Wait()
	if granted, err := state.ReadTaskMeta(stateDir, meta.ID); err != nil || !slices.Contains(granted.Credentials, "sample") {
		t.Fatalf("grants = %v (%v), want the key saved on the card to grant sample", granted.Credentials, err)
	}
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Key{Project: "work", Name: "OTHER_TOKEN"}, newCanary(t)); err != nil {
		t.Fatal(err)
	}
	open, _ := s.Store.credential(card.ID)
	second, err := json.Marshal(credentialSave{ID: open.ID, Generation: open.Generation, Values: map[string]string{"OTHER_TOKEN": newCanary(t)}})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(second), nil)
	s.credentialWork.Wait()

	// Assert
	if closed, _ := s.Store.credential(card.ID); code != http.StatusConflict || closed.State != "saved" {
		t.Fatalf("save = %d %s, card %s, want it refused and the card closed as saved", code, response, closed.State)
	}
	pending, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	notices := slices.DeleteFunc(pending, func(w wake.Record) bool { return !strings.Contains(w.Detail, "outside its card") })
	if len(notices) != 1 {
		t.Fatalf("wakes = %+v, want one telling the CEO the card closed", pending)
	}
	detail := notices[0].Detail
	if !strings.HasPrefix(detail, "OTHER_TOKEN stored for work outside its card") || !strings.Contains(detail, "the keys stored outside it granted task-1 no service") || !strings.HasSuffix(detail, "goblins auth grant task-1 other") || strings.Contains(detail, "no key was saved") {
		t.Fatalf("notice = %q, want it to name OTHER_TOKEN only, say the keys stored outside the card granted task-1 no service and give goblins auth grant task-1 other", detail)
	}
}

func TestTaskCredentialSaveRequiresTheOverlordsOwnBoard(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	s.peerOf = func(netip.AddrPort, netip.AddrPort) (int, error) { return 0, errors.New("unknown peer") }
	s.Options.Credentials = auth.OpenStore
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", Names: []string{"SAMPLE_TOKEN"}, Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}
	value := newCanary(t)
	body, err := json.Marshal(credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{"SAMPLE_TOKEN": value}})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)

	// Assert
	meta, err := state.ReadTaskMeta(stateDir, "task-1")
	if code != http.StatusForbidden || err != nil || !slices.Equal(meta.Credentials, []string{"other"}) {
		t.Fatalf("save = %d, grants %v (%v)", code, meta.Credentials, err)
	}
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	_, found, err := store.Get(auth.Key{Project: "work", Name: "SAMPLE_TOKEN"})
	if err != nil || found || strings.Contains(response, value) {
		t.Fatal("the refused save stored or disclosed its value")
	}
}

func TestTaskCredentialCardNeverGrantsOutsideItsRecordedScope(t *testing.T) {
	for _, scenario := range []string{"dismissed", "withdrawn", "expired", "stale card", "replaced", "cross-project", "undeclared", "changed declaration", "ambiguous", "fetched"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange
			s, stateDir, _ := grantBoard(t)
			asOverlordsBoard(s)
			s.Options.Credentials = auth.OpenStore
			t.Cleanup(s.credentialWork.Wait)
			card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", Names: []string{"SAMPLE_TOKEN"}, Why: "Read the test service"})
			if err != nil {
				t.Fatal(err)
			}
			meta, err := state.ReadTaskMeta(stateDir, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "dismissed", "withdrawn":
				if _, err := s.closeCredential(card.ID, card.Generation, scenario, "overlord", "Not needed"); err != nil {
					t.Fatal(err)
				}
			case "expired":
				if _, err := s.Store.updateCredential(card.ID, func(request *CredentialRequest) { request.ExpiresAt = request.CreatedAt }); err != nil {
					t.Fatal(err)
				}
			case "replaced", "cross-project":
				if scenario == "replaced" {
					meta.SpawnGen = "g2"
				} else {
					meta.Project = filepath.Join(filepath.Dir(meta.Project), "elsewhere")
				}
				if err := state.WriteTaskMeta(stateDir, meta); err != nil {
					t.Fatal(err)
				}
			case "undeclared", "changed declaration", "ambiguous":
				services := `[]`
				if scenario == "changed declaration" {
					services = `[{"name":"replacement","method":"env","env":["SAMPLE_TOKEN"]}]`
				}
				if scenario == "ambiguous" {
					services = `[{"name":"sample","method":"env","env":["SAMPLE_TOKEN"]},{"name":"replacement","method":"env","env":["SAMPLE_TOKEN"]}]`
				}
				if err := os.WriteFile(auth.ManifestPath(s.Store.Home.Data, "work"), []byte(`{"project":"work","services":`+services+`}`), 0600); err != nil {
					t.Fatal(err)
				}
			}

			value := newCanary(t)
			input := credentialSave{ID: card.ID, Generation: card.Generation, Values: map[string]string{"SAMPLE_TOKEN": value}, isFetched: scenario == "fetched"}
			if scenario == "stale card" {
				input.Generation = "old"
			}
			isRefused := slices.Contains([]string{"dismissed", "withdrawn", "expired", "stale card"}, scenario)

			// Act
			if scenario == "fetched" {
				if _, err := s.saveCredentials(input); err != nil {
					t.Fatal(err)
				}
			} else {
				body, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				code, response := askTheBoard(t, s, "POST", "/api/credentials/save", string(body), nil)
				want := http.StatusOK
				if isRefused {
					want = http.StatusConflict
				}
				if code != want {
					t.Fatalf("save = %d %s, want %d", code, response, want)
				}
				if strings.Contains(response, value) {
					t.Fatal("the save response disclosed its value")
				}
			}
			s.credentialWork.Wait()

			// Assert
			after, err := state.ReadTaskMeta(stateDir, "task-1")
			if err != nil || !slices.Equal(after.Credentials, []string{"other"}) {
				t.Fatalf("grants changed to %v (%v)", after.Credentials, err)
			}
			if isRefused {
				store, err := auth.OpenStore()
				if err != nil {
					t.Fatal(err)
				}
				if _, found, err := store.Get(auth.Key{Project: "work", Name: "SAMPLE_TOKEN"}); err != nil || found {
					t.Fatal("a closed or stale card stored its value")
				}
			} else if scenario != "fetched" {
				updated, found := s.Store.credential(card.ID)
				if !found || !strings.HasPrefix(updated.Reason, "No service granted: ") {
					t.Fatal("the save did not report its refused grant")
				}
			}
		})
	}
}

func TestGrantRequestCardRejectsMismatchedOrClosedPresses(t *testing.T) {
	for _, scenario := range []string{"denied", "cancelled", "stale task", "stale card", "another task", "another service", "cross-project", "undeclared", "done"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange
			s, stateDir, _ := grantBoard(t)
			asOverlordsBoard(s)
			t.Cleanup(s.credentialWork.Wait)
			card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", GrantService: "sample", Why: "Read the test service"})
			if err != nil {
				t.Fatal(err)
			}
			input := connectionRequest{Task: "task-1", Generation: "g1", Connection: "service:sample", Action: "grant", Request: card.ID, RequestGeneration: card.Generation}
			switch scenario {
			case "denied", "cancelled":
				closed := "dismissed"
				if scenario == "cancelled" {
					closed = "withdrawn"
				}
				if _, err := s.closeCredential(card.ID, card.Generation, closed, "overlord", "Not needed"); err != nil {
					t.Fatal(err)
				}
			case "stale card":
				input.RequestGeneration = "old"
			case "another task":
				input.Task = "task-2"
			case "another service":
				input.Connection = "service:other"
			case "stale task", "cross-project":
				meta, err := state.ReadTaskMeta(stateDir, "task-1")
				if err != nil {
					t.Fatal(err)
				}
				if scenario == "stale task" {
					meta.SpawnGen = "g2"
				} else {
					meta.Project = filepath.Join(filepath.Dir(meta.Project), "elsewhere")
				}
				if err := state.WriteTaskMeta(stateDir, meta); err != nil {
					t.Fatal(err)
				}
			case "undeclared":
				if err := os.WriteFile(auth.ManifestPath(s.Store.Home.Data, "work"), []byte(`{"project":"work","services":[]}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			code := 0
			if scenario == "done" {
				_, err = s.closeCredential(card.ID, card.Generation, "done", "overlord", "")
				if err != nil {
					code = http.StatusConflict
				}
			} else {
				code, _ = askTheBoard(t, s, "POST", "/api/connections/grant", string(body), nil)
			}

			// Assert
			after, err := state.ReadTaskMeta(stateDir, "task-1")
			if code != http.StatusConflict || err != nil || !slices.Equal(after.Credentials, []string{"other"}) {
				t.Fatalf("press = %d, grants %v (%v)", code, after.Credentials, err)
			}
		})
	}
}

func TestGrantRequestCardGrantsAfterThePressAndWakesTheCEO(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", GrantService: "sample", Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.ReadTaskMeta(stateDir, "task-1")
	if err != nil || !slices.Equal(before.Credentials, []string{"other"}) {
		t.Fatal("filing a card granted credentials")
	}

	// Act
	code, body := askTheBoard(t, s, "POST", "/api/connections/grant", `{"task":"task-1","generation":"g1","connection":"service:sample","action":"grant","request":"`+card.ID+`","request_generation":"`+card.Generation+`"}`, nil)

	// Assert
	after, err := state.ReadTaskMeta(stateDir, "task-1")
	closed, found := s.Store.credential(card.ID)
	if code != http.StatusOK || err != nil || !slices.Equal(after.Credentials, []string{"other", "sample"}) || !found || closed.State != "granted" {
		t.Fatalf("Grant = %d %s, grants %v, card %s (%v)", code, body, after.Credentials, closed.State, err)
	}
	pending, err := wake.Pending(stateDir)
	if err != nil || !slices.ContainsFunc(pending, func(record wake.Record) bool { return strings.Contains(record.Detail, "granted sample") }) {
		t.Fatal("the CEO was not told of the grant")
	}
}

// The Overlord, 2026-10-29, with a picture of a grant card on his phone: "I
// should be allowed to grant service access from my phone and command center,
// shouldn't just be from the PC." Told his private board is proven his only by
// Tailscale's headers, which a program on this PC can forge, he chose "Allow
// it as is". A service grant card's Grant through the private board's gate
// lands, recorded as from his private board; a press with no card, such as a
// revoke from the Connectors page, stays on the PC.
func TestHisPrivateBoardGrantsAServiceOnItsCardAndNothingElse(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	s.Instance = "test-instance"
	board := throughTheGate(t, s)
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", GrantService: "sample", Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	revokeCode, _ := postOnHisPhone(t, board, "/api/connections/grant", `{"task":"task-1","generation":"g1","connection":"service:other","action":"revoke"}`, nil)
	grantCode, grantBody := postOnHisPhone(t, board, "/api/connections/grant", `{"task":"task-1","generation":"g1","connection":"service:sample","action":"grant","request":"`+card.ID+`","request_generation":"`+card.Generation+`"}`, nil)

	// Assert
	after, err := state.ReadTaskMeta(stateDir, "task-1")
	closed, found := s.Store.credential(card.ID)
	if revokeCode != http.StatusForbidden {
		t.Errorf("a revoke through his private board = %d, want it refused: only a grant card's Grant moves to the phone", revokeCode)
	}
	if grantCode != http.StatusOK || err != nil || !slices.Equal(after.Credentials, []string{"other", "sample"}) || !found || closed.State != "granted" {
		t.Fatalf("Grant through his private board = %d %s, grants %v, card %s (%v), want sample granted and the card closed", grantCode, grantBody, after.Credentials, closed.State, err)
	}
	pending, err := wake.Pending(stateDir)
	if err != nil || !slices.ContainsFunc(pending, func(record wake.Record) bool {
		return strings.Contains(record.Detail, "granted sample from "+privateBoard)
	}) {
		t.Errorf("the CEO's queue = %+v, %v, want the grant told as from his own private board", pending, err)
	}
}

func TestGrantRequestCardKeepsTheRecordedGrantAndRecoveryWhenScriptRefreshFails(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	asOverlordsBoard(s)
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", GrantService: "sample", Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.ReadTaskMeta(stateDir, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(before.TaskTmp, state.AuthScriptName)
	const originalScript = "$env:STANDIN = 'unchanged'\n"
	if err := os.WriteFile(script, []byte(originalScript), 0600); err != nil {
		t.Fatal(err)
	}
	cleanupLock := state.CleanupLockName(before.ID)
	if _, err := lock.AcquireExclusiveNamed(stateDir, cleanupLock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.ReleaseExclusiveNamed(stateDir, cleanupLock) })

	// Act
	code, body := askTheBoard(t, s, "POST", "/api/connections/grant", `{"task":"task-1","generation":"g1","connection":"service:sample","action":"grant","request":"`+card.ID+`","request_generation":"`+card.Generation+`"}`, nil)

	// Assert
	after, err := state.ReadTaskMeta(stateDir, "task-1")
	closed, found := s.Store.credential(card.ID)
	if code != http.StatusOK || err != nil || !slices.Equal(after.Credentials, []string{"other", "sample"}) || !found || closed.State != "granted" {
		t.Fatalf("Grant = %d %s, grants %v, card %s (%v)", code, body, after.Credentials, closed.State, err)
	}
	for _, want := range []string{"its auth.ps1 was not rewritten", "run goblins auth refresh task-1"} {
		if !strings.Contains(closed.Reason, want) {
			t.Errorf("card reason = %q, want %q", closed.Reason, want)
		}
	}
	content, err := os.ReadFile(script)
	if err != nil || string(content) != originalScript {
		t.Fatalf("script changed after failed refresh: %v", err)
	}
}

func TestGrantRequestFilingRequiresItsOwnProjectAndDeclaredService(t *testing.T) {
	for _, scenario := range []string{"cross-project", "undeclared", "stale generation", "different goblin"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange
			s, stateDir, _ := grantBoard(t)
			request := CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", TaskGeneration: "g1", Project: "work", GrantService: "sample", Why: "Read the test service"}
			switch scenario {
			case "cross-project":
				request.Project = "another-project"
			case "undeclared":
				request.GrantService = "missing"
			case "stale generation":
				request.TaskGeneration = "old"
			case "different goblin":
				request.By = "goblin"
			}

			// Act
			_, filingErr := s.acceptCredentialRequest(request)

			// Assert
			meta, err := state.ReadTaskMeta(stateDir, "task-1")
			if filingErr == nil || err != nil || !slices.Equal(meta.Credentials, []string{"other"}) || len(s.Store.Snapshot().Credentials) != 0 {
				t.Fatalf("filing = %v, grants %v (%v)", filingErr, meta.Credentials, err)
			}
		})
	}
}

func TestTaskCredentialTerminalGrantsOnlyAfterItStoredTheRequestedName(t *testing.T) {
	// Arrange
	s, stateDir, _ := grantBoard(t)
	s.Options.Credentials = auth.OpenStore
	card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", Names: []string{"SAMPLE_TOKEN"}, Why: "Read the test service"})
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Key{Project: "work", Name: "SAMPLE_TOKEN"}, newCanary(t)); err != nil {
		t.Fatal(err)
	}
	code := 0

	// Act
	s.credentialTerminalEnded(Run{CredentialRequest: card.ID, CredentialNames: []string{"SAMPLE_TOKEN"}}, &code)

	// Assert
	meta, err := state.ReadTaskMeta(stateDir, "task-1")
	if err != nil || !slices.Equal(meta.Credentials, []string{"other", "sample"}) {
		t.Fatalf("grants = %v (%v)", meta.Credentials, err)
	}
	closed, found := s.Store.credential(card.ID)
	if !found || closed.State != "saved" || !slices.Equal(closed.Typed, []string{"SAMPLE_TOKEN"}) {
		t.Fatal("the terminal's card did not record its stored name")
	}
}

// A saved card's grant to a goblin in a turn has its re-source notice held for
// the goblin's next tool call, which still reaches it, so the Overlord is not
// told the goblin could not be told; a notice that reached no terminal still
// tells him (#2015).
func TestTaskCredentialGrantReportsOnlyANoticeThatDidNotReachTheGoblin(t *testing.T) {
	for _, test := range noticeDeliveries {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, stateDir, _ := grantBoard(t)
			s.Options.Credentials = auth.OpenStore
			s.Options.CEO = &CEOConnection{State: stateDir}
			liveNativeGoblin(t, stateDir, "task-1")
			notices := deliverNotices(t, test.delivery)
			card, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", By: "ceo", Identity: strings.Repeat("c", 64), Task: "task-1", Project: "work", Names: []string{"SAMPLE_TOKEN"}, Why: "Read the test service"})
			if err != nil {
				t.Fatal(err)
			}
			store, err := auth.OpenStore()
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Set(auth.Key{Project: "work", Name: "SAMPLE_TOKEN"}, newCanary(t)); err != nil {
				t.Fatal(err)
			}
			code := 0

			// Act
			s.credentialTerminalEnded(Run{CredentialRequest: card.ID, CredentialNames: []string{"SAMPLE_TOKEN"}}, &code)
			s.credentialWork.Wait()

			// Assert
			if len(*notices) != 1 || !strings.Contains((*notices)[0], "credentials refreshed: re-source") {
				t.Fatalf("notices = %q, want one re-source notice", *notices)
			}
			pending, err := wake.Pending(stateDir)
			if err != nil {
				t.Fatal(err)
			}
			told := slices.ContainsFunc(pending, func(record wake.Record) bool {
				return strings.Contains(record.Detail, "could not be told to re-source auth.ps1")
			})
			if told != test.isReportable {
				t.Fatalf("wakes = %+v, want the failed notice told: %v", pending, test.isReportable)
			}
		})
	}
}
