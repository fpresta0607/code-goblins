package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const credentialBoardHost = "127.0.0.1:4310"

// credentialBoard is a board with one open credential request for the
// throwaway scope, a file credential store outside the home, and a refresh
// that records each project it was asked to refresh.
type credentialBoard struct {
	t         *testing.T
	service   *Service
	handler   *HTTP
	home      home.Home
	vault     string
	request   CredentialRequest
	mu        sync.Mutex
	refreshed []string
}

func newCredentialBoard(t *testing.T, names ...string) *credentialBoard {
	t.Helper()
	return newCredentialBoardHolding(t, nil, names...)
}

// newCredentialBoardHolding is a board that took the CEO's request for names
// filed while the project's scope already held a made-up value for each of
// held.
func newCredentialBoardHolding(t *testing.T, held []string, names ...string) *credentialBoard {
	t.Helper()
	return newCredentialBoardFor(t, CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: names, Why: "Charge test cards in the checkout tests", Link: "https://dashboard.stripe.com/apikeys"}, held...)
}

// newCredentialBoardFor is a board that took the CEO's request filed, while
// the request's scope held a made-up value for each of held.
func newCredentialBoardFor(t *testing.T, filed CredentialRequest, held ...string) *credentialBoard {
	t.Helper()
	store, h := testStore(t)
	b := &credentialBoard{t: t, home: h, vault: t.TempDir()}
	t.Setenv(auth.StoreDirEnv, b.vault)
	if len(held) > 0 {
		vault, err := auth.OpenStore()
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range held {
			if err := vault.Set(auth.Key{Project: filed.Project, Name: name}, newCanary(t)); err != nil {
				t.Fatal(err)
			}
		}
	}
	b.service = &Service{Store: store, Instance: "test-instance", Options: Options{
		Credentials: auth.OpenStore,
		RefreshCredentials: func(_ context.Context, project string) ([]string, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.refreshed = append(b.refreshed, project)
			return []string{"task-1"}, nil
		},
	}}
	b.handler = NewHTTP(b.service, credentialBoardHost, nil)
	request, err := b.service.acceptCredentialRequest(filed)
	if err != nil {
		t.Fatal(err)
	}
	b.request = request
	t.Cleanup(b.service.credentialWork.Wait)
	return b
}

// newCanary is a value no file, log or response holds unless the code under
// test put it there. It has a Stripe test secret key's shape, so the board's
// shape check takes it for a Stripe secret key or a name of no known kind.
func newCanary(t *testing.T) string {
	t.Helper()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	return "sk" + "_test_canary" + hex.EncodeToString(random[:])
}

// newWebhookCanary is a canary with a Stripe webhook signing secret's shape.
func newWebhookCanary(t *testing.T) string {
	t.Helper()
	return "whsec" + "_" + newCanary(t)
}

// body is a save of values for the board's request, confirming replace.
func (b *credentialBoard) body(values map[string]string, replace ...string) string {
	b.t.Helper()
	data, err := json.Marshal(struct {
		ID         string            `json:"id"`
		Generation string            `json:"generation"`
		Values     map[string]string `json:"values"`
		Replace    []string          `json:"replace,omitempty"`
	}{b.request.ID, b.request.Generation, values, replace})
	if err != nil {
		b.t.Fatal(err)
	}
	return string(data)
}

// post sends a save the way the board's own page on this machine does, after
// change has had its say over the request.
func (b *credentialBoard) post(handler *HTTP, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.send(handler, "/api/credentials/save", body, change)
}

// send posts body to path the way the board's own page on this machine does.
func (b *credentialBoard) send(handler *HTTP, path, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	b.t.Helper()
	request := httptest.NewRequest("POST", "http://"+handler.Host+path, strings.NewReader(body))
	request.Host = handler.Host
	request.RemoteAddr = "127.0.0.1:50000"
	request.Header.Set("Origin", "http://"+handler.Host)
	request.Header.Set("X-CEO-Token", "test-instance")
	request.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(request)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// vaultValue reads what the credential store holds for name in the request's
// scope, straight from the file store.
func (b *credentialBoard) vaultValue(name string) (string, bool) {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.vault, b.request.Project, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	if err != nil {
		b.t.Fatal(err)
	}
	return string(data), true
}

func (b *credentialBoard) stored() CredentialRequest {
	b.t.Helper()
	for _, request := range b.service.Store.Snapshot().Credentials {
		if request.ID == b.request.ID {
			return request
		}
	}
	b.t.Fatal("the board's request is gone")
	return CredentialRequest{}
}

// filesHolding names every file under root whose content holds text. The
// board removes its transient lock files once it is done with them, so a file
// listed a moment ago may be gone, or on its way out, when it is read: while
// Windows deletes a file a read of it is refused as denied or in use. A read
// that fails is tried again for up to a minute; a file that is then gone holds
// nothing, and a file that stays unreadable fails the test.
func filesHolding(t *testing.T, root, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		deadline := time.Now().Add(time.Minute)
		for err != nil && !errors.Is(err, fs.ErrNotExist) && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
			data, err = os.ReadFile(path)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(text)) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// The Overlord's value goes into the project's scope of the credential
// store and nowhere else, one row at a time: a save of one name stores it and
// leaves the request open for the rest, and the CEO hears which names the
// card still asks for.
func TestCredentialSaveStoresOneRowAndKeepsTheRequestOpenForTheRest(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
	canary := newCanary(t)

	// Act
	response := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": canary}), nil)
	b.service.credentialWork.Wait()

	// Assert
	if response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body)
	}
	if got, found := b.vaultValue("STRIPE_SECRET_KEY"); !found || got != canary {
		t.Fatal("the value did not reach the project's scope")
	}
	if _, err := os.Stat(filepath.Join(b.vault, "STRIPE_SECRET_KEY")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the value reached the shared scope")
	}
	if _, found := b.vaultValue("STRIPE_WEBHOOK_SECRET"); found {
		t.Fatal("a name the Overlord left empty was stored")
	}
	var result struct {
		ID    string   `json:"id"`
		State string   `json:"state"`
		Saved []string `json:"saved"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.ID != b.request.ID || result.State != "open" || !slices.Equal(result.Saved, []string{"STRIPE_SECRET_KEY"}) {
		t.Fatalf("response = %s, want the one name stored and the request still open", response.Body)
	}
	if request := b.stored(); request.State != "open" || !slices.Equal(request.Saved, []string{"STRIPE_SECRET_KEY"}) || request.ClosedAt != nil {
		t.Fatalf("request after one row = %+v, want it open with the one name saved", request)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || !strings.Contains(pending[0].Detail, "STRIPE_SECRET_KEY stored for throwaway") || !strings.Contains(pending[0].Detail, "the card still asks for STRIPE_WEBHOOK_SECRET") {
		t.Fatalf("wakes = %+v, want one naming the stored name and the one still asked for", pending)
	}
}

// A request closes as saved only once every name it asks for is saved by
// it: a name the scope held before the card was filed is one the asker wants
// replaced, so it keeps the card open until its new value is saved (#3029).
// Each save is one row's, as Enter or a paste in its field sends, and a held
// row's save confirms replacing it.
func TestCredentialRequestClosesOnlyOnceEveryNameIsSaved(t *testing.T) {
	for _, test := range []struct {
		name  string
		held  []string
		saves []string
	}{
		{"each row saved in turn", nil, []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"}},
		{"Enter on the new key while the other is held from before", []string{"STRIPE_WEBHOOK_SECRET"}, []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"}},
		{"a replace of one key while the other is held from before", []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"}, []string{"STRIPE_WEBHOOK_SECRET", "STRIPE_SECRET_KEY"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			b := newCredentialBoardHolding(t, test.held, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
			var states []string

			// Act
			for _, name := range test.saves {
				value := newCanary(t)
				if name == "STRIPE_WEBHOOK_SECRET" {
					value = newWebhookCanary(t)
				}
				var replace []string
				if slices.Contains(test.held, name) {
					replace = []string{name}
				}
				response := b.post(b.handler, b.body(map[string]string{name: value}, replace...), nil)
				if response.Code != http.StatusOK {
					t.Fatalf("save of %s = %d %s", name, response.Code, response.Body)
				}
				states = append(states, b.stored().State)
				b.service.credentialWork.Wait()
			}

			// Assert
			want := slices.Repeat([]string{"open"}, len(test.saves)-1)
			if !slices.Equal(states, append(want, "saved")) {
				t.Fatalf("states after each save = %v, want open until the last and then saved", states)
			}
			if request := b.stored(); !slices.Equal(request.Saved, test.saves) || request.ClosedAt == nil || !slices.Equal(request.Replaced, slices.DeleteFunc(slices.Clone(test.saves), func(name string) bool { return !slices.Contains(test.held, name) })) {
				t.Fatalf("request = %+v, want it closed with the saved names and the held ones replaced", request)
			}
			pending, err := wake.Pending(b.home.State)
			if err != nil {
				t.Fatal(err)
			}
			if len(pending) != len(test.saves) || !strings.Contains(pending[0].Detail, "the card still asks for "+test.saves[1]) {
				t.Fatalf("wakes = %+v, want the first save's to name the key still asked for", pending)
			}
		})
	}
}

// A key stored after the card was filed, as the card's copied goblins auth
// store line does without telling the board, counts as done: the card does
// not ask to replace it, and saving the other key on the card closes it.
func TestCredentialRequestClosesOverAKeyStoredAfterItWasFiled(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Key{Project: "throwaway", Name: "STRIPE_SECRET_KEY"}, newCanary(t)); err != nil {
		t.Fatal(err)
	}

	// Act
	response := b.post(b.handler, b.body(map[string]string{"STRIPE_WEBHOOK_SECRET": newWebhookCanary(t)}), nil)
	b.service.credentialWork.Wait()

	// Assert
	if response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body)
	}
	if request := b.stored(); request.State != "saved" || request.ClosedAt == nil || !slices.Equal(request.Saved, []string{"STRIPE_WEBHOOK_SECRET"}) || len(request.Replaced) != 0 || len(request.Held) != 0 {
		t.Fatalf("request = %+v, want it closed with the card's key saved and nothing held at filing", request)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || strings.Contains(pending[0].Detail, "still asks") {
		t.Fatalf("wakes = %+v, want one that asks for nothing more", pending)
	}
}

// A card whose every key was stored outside it after filing, on a board that
// had not looked since, closes as saved once a save shows the board so: the
// save is refused, his Cancel of the Replace it would ask for sends nothing,
// and no open card is left with nothing to act on, to expire later as if
// nobody pressed Done.
func TestCredentialRequestClosesOnceTheBoardFindsEveryKeyStoredOutsideIt(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"STRIPE_SECRET_KEY": newCanary(t), "STRIPE_WEBHOOK_SECRET": newWebhookCanary(t)} {
		if err := store.Set(auth.Key{Project: "throwaway", Name: name}, value); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	response := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": newCanary(t)}), nil)
	b.service.credentialWork.Wait()
	expireErr := b.service.expireCredentials(time.Now().Add(25 * time.Hour))

	// Assert
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "stored now, so it closed") {
		t.Fatalf("save = %d %s, want it refused naming the card closed", response.Code, response.Body)
	}
	if request := b.stored(); expireErr != nil || request.State != "saved" || request.ClosedAt == nil || len(request.Saved) != 0 || len(request.Replaced) != 0 {
		t.Fatalf("request = %+v (%v), want it closed as saved with nothing saved or replaced by it", request, expireErr)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || !strings.Contains(pending[0].Detail, "STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET stored for throwaway outside its card") || strings.Contains(pending[0].Detail, "still asks") || strings.Contains(pending[0].Detail, "no service") {
		t.Fatalf("wakes = %+v, want one telling the CEO both keys were stored outside the card, nothing expired and, with no task, no grant line", pending)
	}
}

// A filing whose scope the board cannot list is refused, so no card is filed
// without knowing which of its keys the scope held, each one the asker wants
// replaced.
func TestCredentialFilingIsRefusedWhenTheStoreCannotBeListed(t *testing.T) {
	for _, test := range []struct {
		name string
		open func() (auth.Store, error)
		want string
	}{
		{name: "a store that cannot be opened", open: func() (auth.Store, error) { return nil, errors.New("the vault is locked") }, want: "cannot be opened"},
		{name: "a store that cannot be listed", open: func() (auth.Store, error) { return unlistableStore{}, nil }, want: "cannot be listed"},
		{name: "no store configured", open: nil, want: "no credential store"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			s := &Service{Store: store, Instance: "test-instance", Options: Options{Credentials: test.open}}

			// Act
			_, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"}, Why: "Charge test cards in the checkout tests"})

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("filing = %v, want it refused saying the store %s", err, test.want)
			}
			if filed := store.Snapshot().Credentials; len(filed) != 0 {
				t.Fatalf("board = %+v, want no card filed", filed)
			}
		})
	}
}

// unlistableStore opens but fails to list what it holds.
type unlistableStore struct{ panickingStore }

func (unlistableStore) Keys() ([]auth.Key, error) { return nil, errors.New("the listing failed") }

// A card filed before the board kept what its scope held at filing takes the
// names it last found stored as held once the board loads it, so a key it
// held still asks to be replaced and saving its other key leaves it open.
func TestCredentialRequestFiledBeforeHeldKeepsAskingForItsHeldKeyOnceLoaded(t *testing.T) {
	// Arrange
	b := newCredentialBoardHolding(t, []string{"STRIPE_SECRET_KEY"}, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
	if _, err := b.service.Store.updateCredential(b.request.ID, func(r *CredentialRequest) { r.Held = nil }); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(b.home)
	if err != nil {
		t.Fatal(err)
	}
	b.service.Store = reopened
	b.handler = NewHTTP(b.service, credentialBoardHost, nil)

	// Act
	response := b.post(b.handler, b.body(map[string]string{"STRIPE_WEBHOOK_SECRET": newWebhookCanary(t)}), nil)
	b.service.credentialWork.Wait()

	// Assert
	if response.Code != http.StatusOK {
		t.Fatalf("save = %d %s, want it taken", response.Code, response.Body)
	}
	if request := b.stored(); request.State != "open" || !slices.Equal(request.Held, []string{"STRIPE_SECRET_KEY"}) || !slices.Equal(stillAsked(request), []string{"STRIPE_SECRET_KEY"}) {
		t.Fatalf("request = %+v, want it open, still asking for the key its scope held", request)
	}
}

// Only the board's own page on this machine, through its own token and
// origin, can save a value, and only names its open request asks for. Each
// refusal stores nothing and leaves the request open: the same board then
// takes the save as the board's page sends it.
func TestCredentialSaveRefusesEverythingButAnOpenRequestFromThisMachine(t *testing.T) {
	header := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	values := func(pairs ...string) func(*credentialBoard, string) string {
		return func(b *credentialBoard, canary string) string {
			sent := map[string]string{}
			for i := 0; i < len(pairs); i += 2 {
				sent[pairs[i]] = strings.ReplaceAll(pairs[i+1], "CANARY", canary)
			}
			return b.body(sent)
		}
	}
	edited := func(edit func(b *credentialBoard, valid string) string) func(*credentialBoard, string) string {
		return func(b *credentialBoard, canary string) string {
			return edit(b, b.body(map[string]string{"STRIPE_SECRET_KEY": canary}))
		}
	}
	for _, test := range []struct {
		name    string
		tailnet bool
		body    func(*credentialBoard, string) string
		change  func(*http.Request)
		code    int
	}{
		{"a board served under a name off this machine", true, nil, nil, http.StatusForbidden},
		{"X-Forwarded-For", false, nil, header("X-Forwarded-For", "100.101.102.103"), http.StatusForbidden},
		{"X-Forwarded-Host", false, nil, header("X-Forwarded-Host", "goblins.example.ts.net"), http.StatusForbidden},
		{"X-Forwarded-Proto", false, nil, header("X-Forwarded-Proto", "https"), http.StatusForbidden},
		{"Forwarded", false, nil, header("Forwarded", "for=100.101.102.103"), http.StatusForbidden},
		{"X-Real-Ip", false, nil, header("X-Real-Ip", "100.101.102.103"), http.StatusForbidden},
		{"Via", false, nil, header("Via", "1.1 tailscale"), http.StatusForbidden},
		{"Tailscale-User-Login", false, nil, header("Tailscale-User-Login", "overlord@example.com"), http.StatusForbidden},
		{"Tailscale-User-Name", false, nil, header("Tailscale-User-Name", "Overlord"), http.StatusForbidden},
		{"Tailscale-User-Profile-Pic", false, nil, header("Tailscale-User-Profile-Pic", "https://example.com/p.png"), http.StatusForbidden},
		{"Tailscale-Headers-Info", false, nil, header("Tailscale-Headers-Info", "https://tailscale.com/s/serve-headers"), http.StatusForbidden},
		{"a peer off this machine", false, nil, func(r *http.Request) { r.RemoteAddr = "100.101.102.103:51234" }, http.StatusForbidden},
		{"no board token", false, nil, func(r *http.Request) { r.Header.Del("X-CEO-Token") }, http.StatusForbidden},
		{"another board's token", false, nil, header("X-CEO-Token", "other-instance"), http.StatusForbidden},
		{"no origin", false, nil, func(r *http.Request) { r.Header.Del("Origin") }, http.StatusForbidden},
		{"a cross-site origin", false, nil, header("Origin", "https://evil.example"), http.StatusForbidden},
		{"a GET", false, nil, func(r *http.Request) { r.Method = "GET" }, http.StatusNotFound},
		{"a PUT", false, nil, func(r *http.Request) { r.Method = "PUT" }, http.StatusNotFound},
		{"a body that is not JSON", false, nil, header("Content-Type", "text/plain"), http.StatusUnsupportedMediaType},
		{"a name the request does not ask for", false, values("STRIPE_SECRET_KEY", "CANARY", "OTHER_SECRET", "CANARY"), nil, http.StatusBadRequest},
		{"a field the save does not take", false, edited(func(_ *credentialBoard, valid string) string {
			return strings.Replace(valid, `"values"`, `"project":"other","values"`, 1)
		}), nil, http.StatusBadRequest},
		{"another generation", false, edited(func(b *credentialBoard, valid string) string {
			return strings.Replace(valid, b.request.Generation, strings.Repeat("0", len(b.request.Generation)), 1)
		}), nil, http.StatusConflict},
		{"a request that is not on the board", false, edited(func(b *credentialBoard, valid string) string {
			return strings.Replace(valid, b.request.ID, "cred-ffffffffffffffff", 1)
		}), nil, http.StatusConflict},
		{"no values", false, values(), nil, http.StatusBadRequest},
		{"an empty value", false, values("STRIPE_SECRET_KEY", "   "), nil, http.StatusBadRequest},
		{"a value with a line break", false, values("STRIPE_SECRET_KEY", "CANARY\nCANARY"), nil, http.StatusBadRequest},
		{"two saves in one body", false, edited(func(_ *credentialBoard, valid string) string { return valid + valid }), nil, http.StatusBadRequest},
		{"a body over its limit", false, values("STRIPE_SECRET_KEY", "CANARY"+strings.Repeat("x", 80<<10)), nil, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			b := newCredentialBoard(t, "STRIPE_SECRET_KEY")
			canary := newCanary(t)
			valid := b.body(map[string]string{"STRIPE_SECRET_KEY": canary})
			body := valid
			if test.body != nil {
				body = test.body(b, canary)
			}
			handler := b.handler
			if test.tailnet {
				handler = NewHTTP(b.service, "goblins.example.ts.net:443", nil)
			}

			// Act
			response := b.post(handler, body, test.change)

			// Assert
			if response.Code != test.code {
				t.Fatalf("save = %d %s, want %d", response.Code, response.Body, test.code)
			}
			if strings.Contains(response.Body.String(), canary) {
				t.Fatal("the refusal repeats the value")
			}
			if _, found := b.vaultValue("STRIPE_SECRET_KEY"); found {
				t.Fatal("a refused save stored a value")
			}
			if request := b.stored(); request.State != "open" {
				t.Fatalf("a refused save left the request %s", request.State)
			}
			if response := b.post(b.handler, valid, nil); response.Code != http.StatusOK {
				t.Fatalf("the board's own save after the refusal = %d %s", response.Code, response.Body)
			}
		})
	}
}

// A row takes one save: the same save sent again, or another value for the
// same name, is refused and the first value stays, while the request still
// takes its other rows.
func TestCredentialRowTakesOneSave(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET")
	first, second := newCanary(t), newCanary(t)
	if response := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": first}), nil); response.Code != http.StatusOK {
		t.Fatalf("first save = %d %s", response.Code, response.Body)
	}

	// Act
	replayed := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": first}), nil)
	changed := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": second}, "STRIPE_SECRET_KEY"), nil)
	other := b.post(b.handler, b.body(map[string]string{"STRIPE_WEBHOOK_SECRET": newWebhookCanary(t)}), nil)

	// Assert
	if replayed.Code != http.StatusConflict || changed.Code != http.StatusConflict {
		t.Fatalf("replay = %d, second value = %d, want both refused", replayed.Code, changed.Code)
	}
	if strings.Contains(replayed.Body.String()+changed.Body.String(), first) || strings.Contains(changed.Body.String(), second) {
		t.Fatal("a refusal repeats a value")
	}
	if got, _ := b.vaultValue("STRIPE_SECRET_KEY"); got != first {
		t.Fatal("a second save changed the stored value")
	}
	if other.Code != http.StatusOK {
		t.Fatalf("the other row's save = %d %s, want it taken", other.Code, other.Body)
	}
}

// A value that cannot be the credential its name names is refused before
// anything is stored, saying why and never repeating the value, and its row
// stays open: the Overlord's STRIPE_TEST_SECRET_KEY once arrived as a single
// character and still showed stored.
func TestCredentialSaveRefusesAValueOfTheWrongShape(t *testing.T) {
	random := "q7Lm2Xv9Rt4Kp8Zw3Nb6Hd1Yc5Fg0Js"
	for _, test := range []struct {
		name, value, says string
	}{
		{"one character", "s", "STRIPE_TEST_SECRET_KEY does not start with sk_test_ or rk_test_"},
		{"a publishable key", "pk" + "_test_" + random, "STRIPE_TEST_SECRET_KEY does not start with sk_test_ or rk_test_"},
		{"a cut-off key", "sk" + "_test_" + "4eC3", "STRIPE_TEST_SECRET_KEY is too short"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			b := newCredentialBoard(t, "STRIPE_TEST_SECRET_KEY")

			// Act
			response := b.post(b.handler, b.body(map[string]string{"STRIPE_TEST_SECRET_KEY": test.value}), nil)

			// Assert
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), test.says) || !strings.Contains(response.Body.String(), "Nothing was stored") {
				t.Fatalf("save = %d %s, want it refused saying %q", response.Code, response.Body, test.says)
			}
			if len(test.value) > 1 && strings.Contains(response.Body.String(), test.value) {
				t.Fatal("the refusal repeats the value")
			}
			if _, found := b.vaultValue("STRIPE_TEST_SECRET_KEY"); found {
				t.Fatal("a value of the wrong shape was stored")
			}
			if request := b.stored(); request.State != "open" || len(request.Saved) != 0 {
				t.Fatalf("request = %+v, want it open with nothing saved", request)
			}
		})
	}
}

// A request nobody saved within its lifetime takes no value, closes as
// expired, and the CEO hears so by name.
func TestExpiredCredentialRequestTakesNoValueAndTellsTheCEO(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY")
	canary := newCanary(t)
	b.service.Store.mu.Lock()
	b.service.Store.db.Credentials[0].ExpiresAt = time.Now().Add(-time.Minute)
	b.service.Store.mu.Unlock()

	// Act
	saved := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": canary}), nil)
	b.service.expireCredentials(time.Now())

	// Assert
	if saved.Code != http.StatusConflict {
		t.Fatalf("save of an expired request = %d %s", saved.Code, saved.Body)
	}
	if _, found := b.vaultValue("STRIPE_SECRET_KEY"); found {
		t.Fatal("an expired request stored a value")
	}
	if request := b.stored(); request.State != "expired" || request.ClosedAt == nil {
		t.Fatalf("request = %+v, want it closed as expired", request)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != "review" || !strings.Contains(pending[0].Detail, "STRIPE_SECRET_KEY") || !strings.Contains(pending[0].Detail, "expired") {
		t.Fatalf("wakes = %+v, want one telling the CEO the request expired", pending)
	}
}

// Expiry waits for a save in flight: a request the save records as saved just
// past its expiry stays saved, and the CEO hears nothing of it expiring.
func TestCredentialExpiryWaitsForASaveInFlight(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY")
	b.service.Store.mu.Lock()
	b.service.Store.db.Credentials[0].ExpiresAt = time.Now().Add(-time.Minute)
	b.service.Store.mu.Unlock()
	b.service.credentialSaves.Lock()
	expired := make(chan error, 1)

	// Act
	go func() { expired <- b.service.expireCredentials(time.Now()) }()
	var finishedDuringSave bool
	select {
	case <-expired:
		finishedDuringSave = true
	case <-time.After(200 * time.Millisecond): // stall-accepted: the expiry is meant to stay blocked on the save, so a stall only makes the wait longer.
	}
	now := time.Now().UTC()
	_, recordErr := b.service.Store.updateCredential(b.request.ID, func(r *CredentialRequest) {
		r.State, r.Saved, r.ClosedAt = "saved", []string{"STRIPE_SECRET_KEY"}, &now
	})
	b.service.credentialSaves.Unlock()
	var expireErr error
	if !finishedDuringSave {
		select {
		case expireErr = <-expired:
		case <-time.After(time.Minute):
			t.Fatal("expiry never finished once the save released the request")
		}
	}

	// Assert
	if finishedDuringSave {
		t.Fatal("expiry acted on the request while a save held it")
	}
	if recordErr != nil || expireErr != nil {
		t.Fatal(recordErr, expireErr)
	}
	if request := b.stored(); request.State != "saved" {
		t.Fatalf("request after the save and expiry = %+v, want it saved", request)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("wakes = %+v, want no expired-unsaved notice for a saved request", pending)
	}
}

// A name that already holds a value in the scope is replaced only when the
// save says so, which the card asks the Overlord first.
func TestCredentialSaveReplacesAStoredValueOnlyWhenConfirmed(t *testing.T) {
	// Arrange
	b := newCredentialBoardHolding(t, []string{"STRIPE_SECRET_KEY"}, "STRIPE_SECRET_KEY")
	old, _ := b.vaultValue("STRIPE_SECRET_KEY")
	replacement := newCanary(t)

	// Act
	unconfirmed := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": replacement}), nil)
	afterRefusal, _ := b.vaultValue("STRIPE_SECRET_KEY")
	stillOpen := b.stored()
	confirmed := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": replacement}, "STRIPE_SECRET_KEY"), nil)

	// Assert
	if unconfirmed.Code != http.StatusConflict || !strings.Contains(unconfirmed.Body.String(), `"existing":["STRIPE_SECRET_KEY"]`) {
		t.Fatalf("unconfirmed save = %d %s, want it refused naming the stored name", unconfirmed.Code, unconfirmed.Body)
	}
	if afterRefusal != old || stillOpen.State != "open" || !slices.Equal(stillOpen.Existing, []string{"STRIPE_SECRET_KEY"}) {
		t.Fatalf("after the refusal the store changed or the request is %+v", stillOpen)
	}
	if confirmed.Code != http.StatusOK {
		t.Fatalf("confirmed save = %d %s", confirmed.Code, confirmed.Body)
	}
	if got, _ := b.vaultValue("STRIPE_SECRET_KEY"); got != replacement {
		t.Fatal("the confirmed save did not replace the value")
	}
	if request := b.stored(); !slices.Equal(request.Replaced, []string{"STRIPE_SECRET_KEY"}) {
		t.Fatalf("request = %+v, want the name recorded as replaced", request)
	}
}

// After a save the project's running goblins are refreshed, and the CEO hears
// which names were stored for which project and who was told, never a value.
func TestCredentialSaveRefreshesTheProjectAndTellsTheCEOTheNamesOnly(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY")
	canary := newCanary(t)

	// Act
	response := b.post(b.handler, b.body(map[string]string{"STRIPE_SECRET_KEY": canary}), nil)
	b.service.credentialWork.Wait()

	// Assert
	if response.Code != http.StatusOK {
		t.Fatalf("save = %d %s", response.Code, response.Body)
	}
	if !slices.Equal(b.refreshed, []string{"throwaway"}) {
		t.Fatalf("refreshed = %v, want the throwaway project once", b.refreshed)
	}
	if request := b.stored(); !slices.Equal(request.Told, []string{"task-1"}) {
		t.Fatalf("request = %+v, want the goblin it told recorded", request)
	}
	pending, err := wake.Pending(b.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != "review" || !strings.Contains(pending[0].Detail, "STRIPE_SECRET_KEY stored for throwaway") || !strings.Contains(pending[0].Detail, "task-1") {
		t.Fatalf("wakes = %+v, want one telling the CEO the name, the project and the goblin told", pending)
	}
	if strings.Contains(pending[0].Detail, canary) {
		t.Fatal("the CEO's wake holds the value")
	}
}

// A panic while a save is handled answers with a fixed message and logs
// nothing: the value it held never reaches the response or the server's log.
func TestCredentialSavePanicLeavesNoTraceOfTheValue(t *testing.T) {
	// Arrange
	b := newCredentialBoard(t, "STRIPE_SECRET_KEY")
	canary := newCanary(t)
	b.service.Options.Credentials = func() (auth.Store, error) { return panickingStore{}, nil }
	var logged bytes.Buffer
	server := httptest.NewUnstartedServer(b.handler)
	server.Config.ErrorLog = log.New(&logged, "", 0)
	server.Start()
	defer server.Close()
	b.handler.Host = strings.TrimPrefix(server.URL, "http://")
	request, err := http.NewRequest("POST", server.URL+"/api/credentials/save", strings.NewReader(b.body(map[string]string{"STRIPE_SECRET_KEY": canary})))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", server.URL)
	request.Header.Set("X-CEO-Token", "test-instance")
	request.Header.Set("Content-Type", "application/json")

	// Act
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()

	// Assert
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("save that panicked = %d %s", response.StatusCode, data)
	}
	if bytes.Contains(data, []byte(canary)) || strings.Contains(logged.String(), canary) {
		t.Fatal("the panic put the value in the response or the server's log")
	}
	if request := b.stored(); request.State != "open" {
		t.Fatalf("a save that stored nothing left the request %s", request.State)
	}
}

// panickingStore fails the way a buggy store could at its worst: panicking
// with the value it was handed.
type panickingStore struct{}

func (panickingStore) Get(auth.Key) (string, bool, error) { return "", false, nil }
func (panickingStore) Set(_ auth.Key, value string) error { panic(value) }
func (panickingStore) Keys() ([]auth.Key, error)          { return nil, nil }
func (panickingStore) Describe() string                   { return "panicking store" }
func (s panickingStore) Seen() auth.Store                 { return s }

// After a save and every kind of refusal, the value is in the credential
// store and nowhere in the home, the board's snapshot or its event stream.
func TestCredentialValueReachesNoRecordSnapshotOrStream(t *testing.T) {
	// Arrange
	_, h := testStore(t)
	vault := t.TempDir()
	t.Setenv(auth.StoreDirEnv, vault)
	s, err := Start(context.Background(), h, Options{Credentials: auth.OpenStore})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	request, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: []string{"STRIPE_SECRET_KEY"}, Why: "Charge test cards"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewHTTP(s, "", nil))
	defer server.Close()
	handler := server.Config.Handler.(*HTTP)
	handler.Host = strings.TrimPrefix(server.URL, "http://")
	canary := newCanary(t)
	save := func(values string) int {
		t.Helper()
		body := `{"id":"` + request.ID + `","generation":"` + request.Generation + `","values":` + values + `}`
		req, _ := http.NewRequest("POST", server.URL+"/api/credentials/save", strings.NewReader(body))
		req.Header.Set("Origin", server.URL)
		req.Header.Set("X-CEO-Token", s.Instance)
		req.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}

	// Act
	refusedName := save(`{"OTHER_SECRET":"` + canary + `"}`)
	saved := save(`{"STRIPE_SECRET_KEY":"` + canary + `"}`)
	replayed := save(`{"STRIPE_SECRET_KEY":"` + canary + `"}`)
	s.credentialWork.Wait()
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	published, _ := json.Marshal(snapshot)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	streamRequest, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/events", nil)
	stream, err := http.DefaultClient.Do(streamRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	lines := bufio.NewReader(stream.Body)
	event := ""
	for !strings.HasPrefix(event, "data: ") {
		if event, err = lines.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	if refusedName != http.StatusBadRequest || saved != http.StatusOK || replayed != http.StatusConflict {
		t.Fatalf("saves = %d, %d, %d; want the stray name refused, the save taken and the replay refused", refusedName, saved, replayed)
	}
	if data, err := os.ReadFile(filepath.Join(vault, "throwaway", "STRIPE_SECRET_KEY")); err != nil || string(data) != canary {
		t.Fatal("the credential store does not hold the value")
	}
	if found := filesHolding(t, h.Root, canary); len(found) != 0 {
		t.Fatalf("the value is in %d files of the home: %v", len(found), found)
	}
	if bytes.Contains(published, []byte(canary)) || !bytes.Contains(published, []byte("STRIPE_SECRET_KEY")) {
		t.Fatal("the snapshot holds the value, or does not name the request")
	}
	if strings.Contains(event, canary) {
		t.Fatal("the event stream holds the value")
	}
}

// A request takes names only: a name, a reason or a link shaped like a value
// is refused, and so is a link that is not a plain https page.
func TestCredentialRequestTakesNamesNeverValues(t *testing.T) {
	random := "q7Lm2Xv9Rt4Kp8Zw3Nb6Hd1Yc5Fg0Js"
	base := CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: []string{"STRIPE_SECRET_KEY"}, Why: "Charge test cards", Link: "https://dashboard.stripe.com/apikeys"}
	t.Run("the request as written is taken", func(t *testing.T) {
		store, _ := testStore(t)
		t.Setenv(auth.StoreDirEnv, t.TempDir())
		s := &Service{Store: store, Options: Options{Credentials: auth.OpenStore}}
		if _, err := s.acceptCredentialRequest(base); err != nil || len(store.Snapshot().Credentials) != 1 {
			t.Fatalf("the base request = %v, want it on the board", err)
		}
	})
	for _, test := range []struct {
		name   string
		change func(*CredentialRequest)
	}{
		{"a name shaped like a key", func(r *CredentialRequest) { r.Names = []string{"sk" + "_live_" + random} }},
		{"a name with a value assigned", func(r *CredentialRequest) { r.Names = []string{"STRIPE_SECRET_KEY=" + "x"} }},
		{"a name of long random text", func(r *CredentialRequest) { r.Names = []string{random} }},
		{"a name that is no variable", func(r *CredentialRequest) { r.Names = []string{"STRIPE SECRET"} }},
		{"no names, link or step", func(r *CredentialRequest) { r.Names, r.Link = nil, "" }},
		{"a name twice", func(r *CredentialRequest) { r.Names = []string{"STRIPE_SECRET_KEY", "STRIPE_SECRET_KEY"} }},
		{"eleven names", func(r *CredentialRequest) {
			r.Names = nil
			for i := range 11 {
				r.Names = append(r.Names, "NAME_"+string(rune('A'+i)))
			}
		}},
		{"a reason holding a key", func(r *CredentialRequest) { r.Why = "use " + "ghp" + "_" + random + " for now" }},
		{"no reason", func(r *CredentialRequest) { r.Why = " " }},
		{"a reason over two lines", func(r *CredentialRequest) { r.Why = "Charge\ntest cards" }},
		{"a link holding a key", func(r *CredentialRequest) { r.Link = "https://example.com/keys/" + random }},
		{"a link with a query", func(r *CredentialRequest) { r.Link = "https://example.com/keys?token=abc" }},
		{"a link with credentials", func(r *CredentialRequest) { r.Link = "https://user:pass@example.com/keys" }},
		{"a plain http link", func(r *CredentialRequest) { r.Link = "http://example.com/keys" }},
		{"a scope that walks", func(r *CredentialRequest) { r.Project = ".." }},
		{"a task that is no task ID", func(r *CredentialRequest) { r.Task = "../task" }},
		{"a task shaped like a key", func(r *CredentialRequest) { r.Task = "sk" + "_live_" + random }},
		{"a step holding a key", func(r *CredentialRequest) { r.Steps = []string{"Paste " + "sk" + "_test_" + random + " here"} }},
		{"an empty step", func(r *CredentialRequest) { r.Steps = []string{"Copy the secret key", " "} }},
		{"a step over two lines", func(r *CredentialRequest) { r.Steps = []string{"Copy the\nsecret key"} }},
		{"a step over 200 characters", func(r *CredentialRequest) { r.Steps = []string{strings.Repeat("Copy the key ", 16)} }},
		{"nine steps", func(r *CredentialRequest) { r.Steps = slices.Repeat([]string{"Copy the key"}, 9) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			t.Setenv(auth.StoreDirEnv, t.TempDir())
			s := &Service{Store: store, Options: Options{Credentials: auth.OpenStore}}
			request := base
			request.Names = slices.Clone(base.Names)
			test.change(&request)

			// Act
			_, err := s.acceptCredentialRequest(request)

			// Assert
			if err == nil {
				t.Fatal("the request was taken")
			}
			if len(store.Snapshot().Credentials) != 0 {
				t.Fatal("a refused request reached the board")
			}
			if strings.Contains(err.Error(), random) {
				t.Fatal("the refusal repeats the value")
			}
		})
	}
}

// A request carries the asker's steps for getting its values, in order, to
// the card's header, and a retry with other steps is another request.
func TestCredentialRequestCarriesItsStepsToTheBoard(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	t.Setenv(auth.StoreDirEnv, t.TempDir())
	s := &Service{Store: store, Options: Options{Credentials: auth.OpenStore}}
	steps := []string{"Sign in to the PrecisionDocs Stripe account", "Reveal the test secret key and copy it"}
	filed := CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: []string{"STRIPE_SECRET_KEY"}, Why: "Charge test cards", Link: "https://dashboard.stripe.com/test/apikeys", Steps: steps}

	// Act
	_, err := s.acceptCredentialRequest(filed)
	retried := filed
	retried.Steps = steps[:1]
	_, retryErr := s.acceptCredentialRequest(retried)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if credentials := store.Snapshot().Credentials; len(credentials) != 1 || !slices.Equal(credentials[0].Steps, steps) {
		t.Fatalf("credentials = %+v, want the one request with its steps in order", credentials)
	}
	if retryErr == nil {
		t.Fatal("a filing of the same ID with other steps was taken as the same request")
	}
}

// Each row shows where its value goes: the repository the request is for,
// the credential scope, and every service of the project's auth.json that
// reads the name, beside the project's goblins, who all get the scope.
func TestCredentialRequestShowsWhereEachValueGoes(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	t.Setenv(auth.StoreDirEnv, t.TempDir())
	manifest := auth.ManifestPath(h.Data, "throwaway")
	if err := os.MkdirAll(filepath.Dir(manifest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"project":"throwaway","services":[
		{"name":"stripe","method":"env","env":["STRIPE_SECRET_KEY"]},
		{"name":"billing","method":"env","env":["STRIPE_SECRET_KEY","STRIPE_WEBHOOK_SECRET"]},
		{"name":"mail","method":"env","env":["MAIL_KEY"],"aliases":{"MAIL_KEY":["RESEND_API_KEY"]}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	repository := filepath.Join(t.TempDir(), "throwaway")
	s := &Service{Store: store, Options: Options{Credentials: auth.OpenStore}}
	base := CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Repository: repository, Names: []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET", "RESEND_API_KEY", "OTHER_KEY"}, Why: "Charge test cards"}

	// Act
	request, err := s.acceptCredentialRequest(base)
	elsewhere := base
	elsewhere.ID, elsewhere.Repository = "cred-1111111111111111", filepath.Join(t.TempDir(), "another")
	_, elsewhereErr := s.acceptCredentialRequest(elsewhere)
	relative := base
	relative.ID, relative.Repository = "cred-2222222222222222", "throwaway"
	_, relativeErr := s.acceptCredentialRequest(relative)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if request.Repository != repository {
		t.Fatalf("repository = %q, want %q", request.Repository, repository)
	}
	want := map[string][]string{"STRIPE_SECRET_KEY": {"stripe", "billing"}, "STRIPE_WEBHOOK_SECRET": {"billing"}, "RESEND_API_KEY": {"mail"}}
	if len(request.Services) != len(want) {
		t.Fatalf("services = %v, want %v", request.Services, want)
	}
	for name, services := range want {
		if !slices.Equal(request.Services[name], services) {
			t.Fatalf("services = %v, want %v", request.Services, want)
		}
	}
	if elsewhereErr == nil || relativeErr == nil {
		t.Fatalf("a repository of another scope = %v, a relative one = %v; want both refused", elsewhereErr, relativeErr)
	}
}

// The card shows each name's format hint from the project's auth.json and
// which names the scope already holds, so it can warn and ask before
// replacing; it never shows a value.
func TestCredentialRequestCarriesFormatHintsAndStoredNames(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	vault := t.TempDir()
	t.Setenv(auth.StoreDirEnv, vault)
	writeManifest := auth.ManifestPath(h.Data, "throwaway")
	if err := os.MkdirAll(filepath.Dir(writeManifest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(writeManifest, []byte(`{"project":"throwaway","services":[],"formats":[{"names":["STRIPE_*"],"prefixes":["sk_","rk_"],"warn":[{"prefix":"sk_live_","say":"Use a restricted rk_live_ key."}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	vaultStore, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	stored := newCanary(t)
	if err := vaultStore.Set(auth.Key{Project: "throwaway", Name: "STRIPE_WEBHOOK_SECRET"}, stored); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: store, Options: Options{Credentials: auth.OpenStore}}

	// Act
	request, err := s.acceptCredentialRequest(CredentialRequest{ID: "cred-0123456789abcdef", Identity: strings.Repeat("c", 64), By: "ceo", Project: "throwaway", Names: []string{"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET", "RESEND_API_KEY"}, Why: "Charge test cards"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	published, _ := json.Marshal(snapshot)

	// Assert
	if len(request.Generation) != 32 || request.State != "open" || !request.ExpiresAt.After(time.Now().Add(23*time.Hour)) {
		t.Fatalf("request = %+v, want it open for a day under a fresh generation", request)
	}
	if !slices.Equal(request.Existing, []string{"STRIPE_WEBHOOK_SECRET"}) {
		t.Fatalf("existing = %v, want the one name the scope holds", request.Existing)
	}
	hinted := map[string]CredentialHint{}
	for _, hint := range request.Hints {
		hinted[hint.Name] = hint
	}
	if hint := hinted["STRIPE_SECRET_KEY"]; !slices.Equal(hint.Prefixes, []string{"sk_", "rk_"}) || len(hint.Warn) != 1 || hint.Warn[0].Prefix != "sk_live_" {
		t.Fatalf("hints = %+v, want STRIPE_SECRET_KEY's from STRIPE_*", request.Hints)
	}
	if _, found := hinted["RESEND_API_KEY"]; found {
		t.Fatal("a name no format names got a hint")
	}
	if len(snapshot.Credentials) != 1 || snapshot.Credentials[0].ID != request.ID || bytes.Contains(published, []byte(stored)) {
		t.Fatal("the snapshot does not show the request, or shows a stored value")
	}
}
