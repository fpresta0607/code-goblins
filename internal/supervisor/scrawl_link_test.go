package supervisor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// Issue #3236: a review page linked in a chat stopped opening once its
// session closed. Its link now shows the page's last version, read-only, and
// a page reopened with goblins review --reopen takes input again.

// closedTestPage is a review page's export: its head inlines a library whose
// strings hold body tags, as the one that draws figures does.
const closedTestPage = `<!doctype html><html><head><script>var shell = "<head></head><body></body>";</script></head><body class="page"><h1>Pick a plan</h1><script type="application/json" data-lavish-choices>{"id": "plan", "options": ["Ship it", "Wait"]}</script></body></html>`

// lavishState writes lavish-axi's state file with one session at key in
// status, as lavish-axi keeps it, and points the supervisor at it.
func lavishState(t *testing.T, key, status string) {
	t.Helper()
	dir := t.TempDir()
	state := `{"sessions": {"` + key + `": {"file": "C:/pages/plan.html", "status": "` + status + `", "ended_by": "user"}}}`
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAVISH_AXI_STATE_DIR", dir)
}

// exportServer stands for the review server on this PC and records what it
// was asked.
func exportServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	asked := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		_, _ = w.Write([]byte(closedTestPage))
	}))
	t.Cleanup(server.Close)
	return server, &asked
}

// openScrawlLink asks service's board to open link, from this PC or, when
// isPhone, from the phone through remote access's gate, as its owner.
func openScrawlLink(t *testing.T, service *Service, link string, isPhone bool) *httptest.ResponseRecorder {
	t.Helper()
	var board http.Handler = NewHTTP(service, "127.0.0.1:4310", nil)
	request := httptest.NewRequest("GET", "http://127.0.0.1:4310/api/scrawl-link?url="+url.QueryEscape(link), nil)
	request.RemoteAddr = "127.0.0.1:52000"
	if isPhone {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		board = remoteaccess.NewGate(ctx, service.Options.RemoteAccess, board)
		request.Host = "pc.example.ts.net:4311"
		request.Header.Set("Tailscale-User-Login", "owner@example.com")
	}
	response := httptest.NewRecorder()
	board.ServeHTTP(response, request)
	return response
}

// linkBoard is a board with no remote access.
func linkBoard(t *testing.T) *Service {
	t.Helper()
	store, _ := testStore(t)
	return &Service{Store: store}
}

func TestAClosedReviewLinkShowsItsLastVersionReadOnlyUntilItIsReopened(t *testing.T) {
	// Arrange
	const key = "f2ae435ad55a056c"
	server, asked := exportServer(t)
	link := server.URL + "/session/" + key
	service := linkBoard(t)
	lavishState(t, key, "ended")

	// Act
	closed := openScrawlLink(t, service, link, false)

	// Assert
	body := closed.Body.String()
	if closed.Code != http.StatusOK || !strings.Contains(body, `<script>var shell = "<head></head><body></body>";</script></head><body class="page"><h1>Pick a plan</h1>`) {
		t.Fatalf("the closed link = %d %q, want the page's last version with its scripts as they were", closed.Code, body)
	}
	if !strings.Contains(body, `</script><div role="status" data-closed-review`) || !strings.HasSuffix(body, "document.body.prepend(document.currentScript.previousElementSibling)</script></body></html>") {
		t.Errorf("the closed page = %q, want a line saying it is closed before its closing body tag, moved to its top", body)
	}
	policy := closed.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(policy, "sandbox allow-scripts ") || strings.Contains(policy, "allow-same-origin") || strings.Contains(policy, "allow-forms") {
		t.Errorf("the closed page's policy = %q, want it sandboxed with no way to send anything", policy)
	}
	if strings.Join(*asked, " ") != "/api/"+key+"/export" {
		t.Errorf("the review server was asked %v, want its export alone, which carries no Scrawl input", *asked)
	}

	// Act: goblins review --reopen leaves the session open again.
	lavishState(t, key, "open")
	reopened := openScrawlLink(t, service, link, false)

	// Assert
	if reopened.Code != http.StatusTemporaryRedirect || reopened.Header().Get("Location") != link {
		t.Errorf("the reopened link = %d to %q, want the live review at %q", reopened.Code, reopened.Header().Get("Location"), link)
	}
	if len(*asked) != 1 {
		t.Errorf("the review server was asked %v after the reopen, want nothing more", *asked)
	}
}

func TestAScrawlLinkOnThisPCOpensOnlyAReviewSessionOnItsLoopback(t *testing.T) {
	for link, want := range map[string]int{
		"http://127.0.0.1:4387/session/f2ae435ad55a056c":         http.StatusTemporaryRedirect,
		"http://localhost:4387/session/f2ae435ad55a056c":         http.StatusTemporaryRedirect,
		"http://127.0.0.1:4387/session/f2ae435ad55a056c/":        http.StatusTemporaryRedirect,
		"http://169.254.169.254/session/f2ae435ad55a056c":        http.StatusBadRequest,
		"https://example.org/session/f2ae435ad55a056c":           http.StatusBadRequest,
		"http://127.0.0.1:4387/artifact/f2ae435ad55a056c":        http.StatusBadRequest,
		"http://127.0.0.1:4387/session/":                         http.StatusBadRequest,
		"http://someone@127.0.0.1:4387/session/f2ae435ad55a056c": http.StatusBadRequest,
	} {
		t.Run(link, func(t *testing.T) {
			// Arrange
			lavishState(t, "f2ae435ad55a056c", "open")

			// Act
			response := openScrawlLink(t, linkBoard(t), link, false)

			// Assert
			if response.Code != want {
				t.Fatalf("opening %q = %d %q, want %d", link, response.Code, response.Body.String(), want)
			}
		})
	}
}

func TestALiveReviewLinkStillOpensWhileScrawlsStateCannotBeRead(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"sessions": {`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAVISH_AXI_STATE_DIR", dir)
	const link = "http://127.0.0.1:4387/session/f2ae435ad55a056c"

	// Act
	response := openScrawlLink(t, linkBoard(t), link, false)

	// Assert
	if response.Code != http.StatusTemporaryRedirect || response.Header().Get("Location") != link {
		t.Errorf("opening %q = %d to %q, want the live review", link, response.Code, response.Header().Get("Location"))
	}
}

func TestAClosedReviewLinkedByAnAddressNotOnThisPCIsRefusedWithNothingAsked(t *testing.T) {
	// Arrange
	server, asked := exportServer(t)
	lavishState(t, "f2ae435ad55a056c", "ended")
	link := strings.Replace(server.URL, "127.0.0.1", "192.0.2.20", 1) + "/session/f2ae435ad55a056c"

	// Act
	response := openScrawlLink(t, linkBoard(t), link, false)

	// Assert
	if response.Code != http.StatusBadRequest || len(*asked) != 0 {
		t.Errorf("a closed review linked at %q = %d %q, asked %v; want it refused with nothing asked", link, response.Code, response.Body.String(), *asked)
	}
}

// From the phone a review link goes through remote access, closed or live:
// with Scrawl reviews off, nothing on this PC is asked for the page.
func TestAReviewLinkFromThePhoneNeedsScrawlReviewsOnUnderRemoteAccess(t *testing.T) {
	for _, status := range []string{"ended", "open"} {
		t.Run(status, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			manager := &remoteaccess.Manager{State: h.State, Target: "http://127.0.0.1:4310", Commands: &remoteCommands{}}
			if _, err := manager.Enable(context.Background()); err != nil {
				t.Fatal(err)
			}
			server, asked := exportServer(t)
			lavishState(t, "f2ae435ad55a056c", status)
			service := &Service{Store: store, Instance: "instance", Options: Options{RemoteAccess: manager}}

			// Act
			response := openScrawlLink(t, service, server.URL+"/session/f2ae435ad55a056c", true)

			// Assert
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "turn Scrawl reviews on") || len(*asked) != 0 {
				t.Errorf("the phone's link to a %s review = %d %q, asked %v; want it refused until Scrawl reviews are on, with nothing asked", status, response.Code, response.Body.String(), *asked)
			}
		})
	}
}
