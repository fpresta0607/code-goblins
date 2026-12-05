package supervisor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/browserlogin"
	"github.com/fpresta0607/code-goblins/internal/clipboard"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/waiting"
)

type cachedResponse struct {
	body []byte
	at   time.Time
}
type HTTP struct {
	Service *Service
	Host    string
	Assets  fs.FS
	// GoblinHooks serves the hooks a Claude Code goblin posts to the board
	// under install.GoblinHookPrefix, and proves each came from the goblin's
	// own terminal: its Claude Code sends no Origin and holds no board token.
	GoblinHooks   http.Handler
	mu            sync.Mutex
	cache         map[string]cachedResponse
	gitSlots      chan struct{}
	streams       chan struct{}
	terminalSlots chan struct{}
	// nativeSlots bounds the native terminal views open at once: the board
	// keeps every goblin terminal it opened live, so it is far above Herdr's.
	nativeSlots chan struct{}
	// messageSlots bounds the message views streaming at once, which the
	// board keeps live as it keeps its terminals.
	messageSlots chan struct{}
	terminals    map[string]*terminalLease
	openTerminal func(context.Context, string, string, bool, int, int) (herdr.TerminalStream, error)
	terminalTick time.Duration
	// relays holds every open view of each native terminal, by task, and a
	// view's output is bounded by terminalWindow unacknowledged bytes and
	// terminalBacklog bytes waiting to be sent.
	relays          map[string]map[*nativeRelay]struct{}
	terminalWindow  int
	terminalBacklog int
	editor          execx.Starter
	editorLookup    func(string) (string, error)
	pickFolder      func(context.Context, string) (string, error)
	folderPickerMu  sync.Mutex
	// openWindow starts a Windows Terminal window running a program.
	openWindow func(ctx context.Context, program string, args ...string) error
	// putImage puts a PNG picture on this PC's clipboard.
	putImage func(picture []byte) error
	// build names the bundle in Assets: its index.html names every hashed
	// file of the bundle, so any rebuild changes it.
	build string
	// hashed holds the files under assets/ the build named by their content,
	// and compressed each script and style once gzip-compressed (#1966).
	hashed       map[string]bool
	compressedMu sync.Mutex
	compressed   map[string][]byte
	// dictation is the engine's one download; dictationWork waits for it
	// and for each warming, and dictationSlot runs one engine at a time.
	dictation         dictationFetch
	dictationWork     sync.WaitGroup
	dictationSlot     chan struct{}
	dictationPatience time.Duration
	// refusals holds when each kind of refused board press last woke the CEO.
	refusals map[string]time.Time
	// fileListings keeps each session folder's file list for the composer's
	// "@" list, and fileListingsMu lets one listing run at a time.
	fileListingsMu sync.Mutex
	fileListings   map[string]fileListing
	// screenSlots bounds the Screen views open at once.
	screenSlots chan struct{}
	// devToolsGuard proves a goblin's browser session is a process of this
	// PC's own user before it reaches the goblin's browser.
	devToolsGuard func(http.Handler) http.Handler
}

func NewHTTP(s *Service, host string, assets fs.FS) *HTTP {
	build := ""
	var hashed map[string]bool
	if assets != nil {
		hashed = hashedFiles(assets)
		if page, err := fs.ReadFile(assets, "index.html"); err == nil {
			sum := sha256.Sum256(page)
			build = hex.EncodeToString(sum[:8])
		}
	}
	return &HTTP{build: build, hashed: hashed, compressed: map[string][]byte{}, Service: s, Host: host, Assets: assets, cache: map[string]cachedResponse{}, gitSlots: make(chan struct{}, 2), streams: make(chan struct{}, 8), terminalSlots: make(chan struct{}, 8), nativeSlots: make(chan struct{}, 32), messageSlots: make(chan struct{}, 32), terminals: map[string]*terminalLease{}, openTerminal: herdr.OpenTerminal, terminalTick: 5 * time.Second, relays: map[string]map[*nativeRelay]struct{}{}, terminalWindow: 1 << 20, terminalBacklog: 8 << 20, editor: execx.OSRunner{}, editorLookup: exec.LookPath, openWindow: windowsTerminal, putImage: clipboard.SetImage, dictationSlot: make(chan struct{}, 1), dictationPatience: dictationPatience, fileListings: map[string]fileListing{}, screenSlots: make(chan struct{}, 16), devToolsGuard: browserlogin.OwnerOnly}
}

func (h *HTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// The only image from outside the board is a GitHub avatar of someone
	// who works in a project.
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data: https://avatars.githubusercontent.com; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	w.Header().Set("Cache-Control", "no-store")
	if r.Host != h.Host {
		apiError(w, 403, "Untrusted Host")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+h.Host {
		apiError(w, 403, "Untrusted origin")
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		apiError(w, 403, "Cross-site request refused")
		return
	}
	if strings.HasPrefix(r.URL.Path, install.GoblinHookPrefix) && h.GoblinHooks != nil {
		if offMachine(r, h.Host) != "" {
			apiError(w, 403, "A goblin's hooks post from this PC")
			return
		}
		h.GoblinHooks.ServeHTTP(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		if r.Header.Get("Origin") != "http://"+h.Host || r.Header.Get("X-CEO-Token") != h.Service.Instance {
			apiError(w, 403, "Refresh the board before submitting an action")
			return
		}
	}
	switch {
	case r.URL.Path == "/api/alive" && r.Method == "GET":
		// Liveness for goblins and its status and stop: the supervisor's own
		// pid, answered without building the fleet's snapshot, which can
		// take longer than any launcher waits. Its home tells a goblins that
		// finds the board's address in use whose fleet holds it.
		respond(w, 200, struct {
			PID  int    `json:"pid"`
			Home string `json:"home"`
		}{os.Getpid(), h.Service.Store.Home.Root})
	case r.URL.Path == "/api/snapshot" && r.Method == "GET":
		snapshot, err := h.Service.SnapshotSince(h.Service.Revision())
		if err != nil {
			apiError(w, 503, err.Error())
			return
		}
		snapshot.Build = h.build
		respond(w, 200, snapshot)
	case r.URL.Path == "/api/waiting" && r.Method == "GET":
		instance, items, err := h.Service.Waiting()
		if err != nil {
			apiError(w, 503, err.Error())
			return
		}
		respond(w, 200, waiting.Look{Instance: instance, Items: items})
	case r.URL.Path == "/api/actions-spend" && r.Method == "GET":
		h.actionsSpend(w, r)
	case r.URL.Path == "/api/actions-spend/repair" && r.Method == "POST":
		h.repairActionsSpend(w, r)
	case r.URL.Path == "/api/items/closed" && r.Method == "GET":
		// History when it opens, or the question the Overlord opened a
		// Change answer on from elsewhere, such as his AFK report.
		items := boardItems(h.Service.Store.Snapshot())
		if id := r.URL.Query().Get("question"); id != "" {
			respond(w, 200, Items{Questions: slices.DeleteFunc(items.Questions, func(question Question) bool { return question.ID != id })})
		} else {
			respond(w, 200, history(items))
		}
	case r.URL.Path == "/api/events" && r.Method == "GET":
		h.stream(w, r)
	case r.URL.Path == "/api/terminal/stream" && r.Method == "POST":
		h.terminalStream(w, r)
	case r.URL.Path == "/api/terminal/input" && r.Method == "POST":
		h.terminalInput(w, r)
	case r.URL.Path == "/api/terminal/history" && r.Method == "POST":
		h.terminalHistory(w, r)
	case r.URL.Path == "/api/terminal/open" && r.Method == "POST":
		h.openTerminalWindow(w, r)
	case r.URL.Path == "/api/terminal/native" && r.Method == "GET":
		h.nativeTerminal(w, r)
	case r.URL.Path == "/api/machine-terminals" && r.Method == "GET":
		h.machineTerminals(w, r)
	case r.URL.Path == "/api/machine-terminals/open" && r.Method == "POST":
		h.openMachineTerminal(w, r)
	case r.URL.Path == "/api/machine-terminals/close" && r.Method == "POST":
		h.closeMachineTerminal(w, r)
	case r.URL.Path == "/api/screen" && r.Method == "GET":
		h.screen(w, r)
	case r.URL.Path == "/api/browser/devtools" && r.Method == "GET":
		h.taskDevTools(w, r)
	case r.URL.Path == "/api/terminal/image" && r.Method == "POST":
		h.pasteTerminalImage(w, r)
	case r.URL.Path == "/api/messages" && r.Method == "GET":
		h.messages(w, r)
	case r.URL.Path == "/api/highlights" && r.Method == "GET":
		h.highlights(w, r)
	case r.URL.Path == "/api/code-run" && r.Method == "POST":
		h.codeRun(w, r)
	case r.URL.Path == "/api/workspace" && r.Method == "GET":
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		value, err := h.Service.workspaceDetail(ctx, r.URL.Query().Get("task"), r.URL.Query().Get("generation"))
		if err != nil {
			apiError(w, 409, err.Error())
			return
		}
		respond(w, 200, value)
	case r.URL.Path == "/api/dictation" && r.Method == "GET":
		h.dictationStatus(w)
	case r.URL.Path == "/api/dictation" && r.Method == "POST":
		h.dictate(w, r)
	case r.URL.Path == "/api/dictation/warm" && r.Method == "POST":
		h.warmDictation(w, r)
	case r.URL.Path == "/api/dictations" && r.Method == "GET":
		h.recentDictations(w, r)
	case r.URL.Path == "/api/dictations" && r.Method == "POST":
		h.keepDictation(w, r)
	case r.URL.Path == "/api/connectors" && r.Method == "GET":
		h.readConnectors(w, r)
	case r.URL.Path == "/api/connectors/refresh" && r.Method == "POST":
		h.refreshConnectors(w, r)
	case r.URL.Path == "/api/connectors/fix" && r.Method == "POST":
		h.fixConnector(w, r)
	case r.URL.Path == "/api/connectors/remove" && r.Method == "POST":
		h.removeConnector(w, r)
	case r.URL.Path == "/api/connectors/add" && r.Method == "POST":
		h.addConnector(w, r)
	case r.URL.Path == "/api/connections/grant" && r.Method == "POST":
		h.grantConnection(w, r)
	case r.URL.Path == "/api/credentials/save" && r.Method == "POST":
		h.saveCredentials(w, r)
	case r.URL.Path == "/api/credentials/close" && r.Method == "POST":
		h.closeCredentialCard(w, r)
	case r.URL.Path == "/api/credentials/reopen" && r.Method == "POST":
		h.reopenCredentialCard(w, r)
	case r.URL.Path == "/api/credentials/window" && r.Method == "POST":
		h.openCredentialWindow(w, r)
	case r.URL.Path == "/api/credentials/fetch" && r.Method == "POST":
		h.fetchFromCard(w, r)
	case r.URL.Path == "/api/browser-signins/open" && r.Method == "POST":
		h.openBrowserSignIn(w, r)
	case r.URL.Path == "/api/browser-logins/sign-out" && r.Method == "POST":
		h.endBrowserLogin(w, r, false)
	case r.URL.Path == "/api/browser-logins/forget" && r.Method == "POST":
		h.endBrowserLogin(w, r, true)
	case r.URL.Path == "/api/credentials/terminal" && r.Method == "POST":
		h.openCredentialTerminal(w, r)
	case r.URL.Path == "/api/workspace/open" && r.Method == "POST":
		h.openWorkspace(w, r)
	case r.URL.Path == "/api/cards/open-path" && r.Method == "POST":
		h.openCardPath(w, r)
	case r.URL.Path == "/api/actions" && r.Method == "POST":
		h.action(w, r)
	case r.URL.Path == "/api/composer/file" && r.Method == "POST":
		h.keepComposerFile(w, r)
	case r.URL.Path == "/api/composer/file" && r.Method == "GET":
		h.composerFile(w, r)
	case r.URL.Path == "/api/commands" && r.Method == "GET":
		h.commands(w, r)
	case r.URL.Path == "/api/files" && r.Method == "GET":
		h.sessionFiles(w, r)
	case r.URL.Path == "/api/order" && r.Method == "POST":
		h.order(w, r)
	case r.URL.Path == "/api/announce" && r.Method == "POST":
		h.announceItems(w, r)
	case r.URL.Path == "/api/window/move" && r.Method == "POST":
		h.moveWindowFromBoard(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/afk/report/") && r.Method == "GET":
		h.afkReportFile(w, r)
	case r.URL.Path == "/api/pc/restart" && r.Method == "POST":
		h.restartPCFromBoard(w, r)
	case r.URL.Path == "/api/quit" && r.Method == "POST":
		h.quitFromBoard(w, r)
	case r.URL.Path == "/api/afk" && r.Method == "POST":
		h.switchAFKFromBoard(w, r)
	case r.URL.Path == "/api/tasks/start" && r.Method == "POST":
		h.startTask(w, r)
	case r.URL.Path == "/api/tasks/lifecycle" && r.Method == "POST":
		h.lifecycleTask(w, r)
	case r.URL.Path == "/api/tasks/cloud" && r.Method == "POST":
		h.cloudWork(w, r)
	case r.URL.Path == "/api/tasks/adjust" && r.Method == "POST":
		h.adjustTask(w, r)
	case r.URL.Path == "/api/tasks/engine" && r.Method == "POST":
		h.selectTaskEngine(w, r)
	case r.URL.Path == "/api/setup" && r.Method == "GET":
		h.setup(w, r)
	case r.URL.Path == "/api/setup/folder" && r.Method == "POST":
		h.chooseProjectsFolder(w, r)
	case r.URL.Path == "/api/engines" && r.Method == "GET":
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		catalog, err := h.Service.engineCatalog(ctx, execx.OSRunner{})
		if err != nil {
			apiError(w, 500, err.Error())
			return
		}
		respond(w, 200, catalog)
	case r.URL.Path == "/api/setup/start" && r.Method == "POST":
		h.startCEO(w, r)
	case r.URL.Path == "/api/ceo/reopen" && r.Method == "POST":
		h.reopenCEO(w, r)
	case r.URL.Path == "/api/ceo/restart" && r.Method == "POST":
		h.restartCEO(w, r)
	case r.URL.Path == "/api/ceo/engine" && r.Method == "POST":
		h.selectCEOEngine(w, r)
	case r.URL.Path == "/api/ceo/update" && r.Method == "POST":
		h.updateCEO(w, r)
	case r.URL.Path == "/api/harness/update-check" && r.Method == "POST":
		h.checkHarnessUpdate(w, r)
	case r.URL.Path == "/api/ceo/report" && r.Method == "POST":
		h.reportBoardError(w, r)
	case r.URL.Path == "/api/start-at-login" && r.Method == "POST":
		h.setStartAtLogin(w, r)
	case r.URL.Path == "/api/scrawl-link" && r.Method == "GET":
		h.scrawlLink(w, r)
	case r.URL.Path == "/api/remote/machines" && r.Method == "GET":
		h.remoteMachines(w, r)
	case r.URL.Path == "/api/link/machines" && r.Method == "GET":
		h.linkedMachines(w, r)
	case r.URL.Path == "/api/link/add" && r.Method == "POST":
		h.addMachine(w, r)
	case r.URL.Path == "/api/link/leave" && r.Method == "POST":
		h.runOnMachine(w, r, "leave")
	case r.URL.Path == "/api/link/restart" && r.Method == "POST":
		h.runOnMachine(w, r, "restart")
	case r.URL.Path == "/api/push" && (r.Method == "GET" || r.Method == "POST"):
		h.push(w, r)
	case r.URL.Path == "/api/remote" && (r.Method == "GET" || r.Method == "POST"):
		h.remoteAccess(w, r)
	case r.URL.Path == "/api/dev-drive" && r.Method == "POST":
		h.setDevDrive(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/questions/") && r.Method == "GET":
		h.questionImage(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/reviews/") && r.Method == "GET":
		h.reviewImage(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/runs/") && r.Method == "GET":
		h.runOutput(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/tasks/") && r.Method == "GET":
		h.task(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/"):
		apiError(w, 404, "Unknown endpoint or method")
	case (r.Method == "GET" || r.Method == "HEAD") && h.Assets != nil:
		if r.URL.Path != "/" && !strings.HasPrefix(r.URL.Path, "/assets/") && r.URL.Path != "/favicon.svg" && r.URL.Path != "/manifest.webmanifest" && r.URL.Path != "/push-worker.js" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/manifest.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		// A browser registers a worker only as JavaScript, which Windows may
		// name otherwise in its registry, such as text/plain.
		if r.URL.Path == "/push-worker.js" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		if r.URL.Path == "/" {
			data, err := fs.ReadFile(h.Assets, "index.html")
			if err != nil {
				http.Error(w, "Board assets unavailable", 503)
				return
			}
			var nonceBytes [24]byte
			if _, err := rand.Read(nonceBytes[:]); err != nil {
				http.Error(w, "Board could not start", 500)
				return
			}
			nonce := base64.RawStdEncoding.EncodeToString(nonceBytes[:])
			w.Header().Set("Content-Security-Policy", strings.Replace(w.Header().Get("Content-Security-Policy"), "style-src 'self'", "style-src 'self' 'nonce-"+nonce+"'", 1))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.Method == "GET" {
				h.grantHisBoard(w, r)
				_, _ = io.WriteString(w, strings.Replace(string(data), "<head>", `<head><meta name="ceo-style-nonce" content="`+nonce+`"><meta name="ceo-build" content="`+h.build+`">`, 1))
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			h.serveAsset(w, r)
			return
		}
		http.FileServer(http.FS(h.Assets)).ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

func respond[T interface{}](w http.ResponseWriter, status int, value T) {
	data, err := json.Marshal(value)
	if err != nil {
		apiError(w, 500, "Response encoding failed")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
func apiError(w http.ResponseWriter, status int, message string) {
	respond(w, status, struct {
		Error string `json:"error"`
	}{bounded(message, 1500)})
}

func (h *HTTP) stream(w http.ResponseWriter, r *http.Request) {
	select {
	case h.streams <- struct{}{}:
		defer func() { <-h.streams }()
	default:
		apiError(w, 429, "Too many event streams")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		apiError(w, 500, "Streaming unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, unsubscribe := h.Service.subscribe()
	defer unsubscribe()
	beats, unwatch := h.Service.watchMeters()
	defer unwatch()
	send := func(format string, args ...any) error {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	// A snapshot reads the fleet from disk, which can take seconds, so each
	// is waited for away from this loop, one at a time, while the loop goes on
	// sending the Command Center's items the moment the store changes: what
	// the Overlord or the CEO answered leaves every board at once, whatever a
	// build takes. Every stream shares the build (see SnapshotSince). stale
	// says the fleet changed while this stream waited for one, so it asks for
	// another. The service publishes at least every snapshotRefresh, so a
	// stream needs no clock of its own.
	type build struct {
		snapshot Snapshot
		err      error
	}
	built := make(chan build, 1)
	building, stale := false, false
	begin := func(need uint64) {
		building, stale = true, false
		go func() {
			snapshot, err := h.Service.SnapshotSince(need)
			built <- build{snapshot, err}
		}()
	}
	// view is what the board holds, key by key, as this stream last sent it,
	// and nil before its first snapshot: every event after that one is a
	// change to it, so the board receives only what changed. sent is the
	// items the board has, as they were last sent to it. readings are the
	// snapshot's time, revision and meters as the board was last sent them,
	// which go after each change in an event of their own (see takeReadings).
	// live is the meters as the beat last sent them, in the live event, which
	// the board lays over its meter box alone (#3395).
	var view, readings, live map[string]json.RawMessage
	var sent []byte
	sendChange := func(event string, held *map[string]json.RawMessage, next map[string]json.RawMessage) error {
		changed, isChanged := changeOfKeys(*held, next)
		*held = next
		if !isChanged {
			return nil
		}
		data, err := json.Marshal(changed)
		if err != nil {
			return err
		}
		return send("event: %s\ndata: %s\n\n", event, data)
	}
	// A board that connects is sent the newest snapshot already built at
	// once, and the next build after it when the fleet changed since that
	// one began. Waiting for a build newer than the fleet's latest change,
	// which comes about once a second, waited for the build under way and
	// the one after it, and on 2026-12-02 one build took 5 to 55 seconds
	// while the system drive was slow to open files, so the board and its
	// Modern Chat stayed empty that long (#3217).
	if latest, began, isBuilt := h.Service.LatestSnapshot(); isBuilt {
		building, stale = true, began < h.Service.Revision()
		built <- build{latest, nil}
	} else {
		begin(h.Service.Revision())
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.Service.done:
			return
		case result := <-built:
			building = false
			if result.err != nil {
				return
			}
			// The items are read again as the snapshot is sent, so one built
			// before an answer never shows its item open after the board
			// was told it closed.
			snapshot := result.snapshot
			items, revision := h.Service.Items()
			snapshot.setItems(items)
			snapshot.Revision, snapshot.Build = revision, h.build
			data, err := json.Marshal(snapshot)
			if err != nil {
				return
			}
			if sent, err = json.Marshal(items); err != nil {
				return
			}
			next := keysOf(data)
			read := takeReadings(next)
			if view == nil {
				if send("id: %s:%d\nevent: snapshot\ndata: %s\n\n", snapshot.Instance, snapshot.Revision, data) != nil {
					return
				}
				view, readings = next, read
			} else if sendChange("change", &view, next) != nil || sendChange("meters", &readings, read) != nil {
				return
			}
			if stale {
				begin(revision)
			}
		case <-beats:
			if view == nil {
				continue
			}
			next, err := h.Service.meterKeys()
			if err != nil || sendChange("live", &live, next) != nil {
				return
			}
		case <-ch:
			items, revision := h.Service.Items()
			body, err := json.Marshal(items)
			if err != nil {
				return
			}
			if view != nil && !bytes.Equal(body, sent) {
				data, err := json.Marshal(itemsEvent{h.Service.Instance, revision, items})
				if err != nil {
					return
				}
				next := maps.Clone(view)
				maps.Copy(next, keysOf(data))
				read := maps.Clone(readings)
				maps.Copy(read, takeReadings(next))
				if sendChange("change", &view, next) != nil || sendChange("meters", &readings, read) != nil {
					return
				}
				sent = body
			}
			if building {
				stale = true
			} else {
				begin(revision)
			}
		}
	}
}

func (h *HTTP) action(w http.ResponseWriter, r *http.Request) {
	asked := time.Now()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		apiError(w, 415, "JSON required")
		return
	}
	var input struct {
		ID         string `json:"id"`
		Kind       string `json:"kind"`
		TaskID     string `json:"task_id"`
		Generation string `json:"generation"`
		Text       string `json:"text"`
		File       string `json:"file"`
		Line       int    `json:"line"`
		EndLine    int    `json:"end_line"`
		Side       string `json:"side"`
		Head       string `json:"head"`
		Revision   string `json:"revision"`
		DiffID     string `json:"diff_id"`
		QuestionID string `json:"question_id"`
		ReviewID   string `json:"review_id"`
		RunID      string `json:"run_id"`
		ShippedID  string `json:"shipped_id"`
		AnswerKind string `json:"answer_kind"`
		Target     string `json:"target"`
		// With names, on the one Send now of his queued messages together,
		// the board's messages beside Target that go with it as one (#3339).
		With []string `json:"with"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		// A body past the cap is refused in words that name it, never as JSON
		// the board could not read, as a long paste into the chat's box was
		// before the box kept one as a file (#2404).
		var tooLong *http.MaxBytesError
		if errors.As(err, &tooLong) {
			apiError(w, http.StatusRequestEntityTooLarge, "It is longer than the 24 KiB the board takes in one go.")
			return
		}
		apiError(w, 400, "Invalid action JSON")
		return
	}
	var extra json.RawMessage
	if decoder.Decode(&extra) != io.EOF {
		apiError(w, 400, "Only one action is accepted")
		return
	}
	// A message goes to whichever CEO or goblin session runs when it is
	// delivered, and a delete names the message by its goblin and words, so
	// neither needs a recipient identity.
	if input.Generation == "" && input.Kind != "message" && input.Kind != "message_withdraw" && input.Kind != "message_now" {
		apiError(w, 409, "Recipient identity is required; refresh the board")
		return
	}
	if input.File != "" && !SafeFilePath(input.File) {
		apiError(w, 400, "Unsafe file path")
		return
	}
	if len(input.With) > 0 && input.Kind != "message_now" {
		apiError(w, 400, "Only a Send now names messages to send with it.")
		return
	}
	a := Action{ID: input.ID, Kind: input.Kind, TaskID: input.TaskID, Generation: input.Generation, Text: input.Text, File: input.File, Line: input.Line, EndLine: input.EndLine, Side: input.Side, Head: input.Head, Revision: input.Revision, DiffID: input.DiffID, QuestionID: input.QuestionID, ReviewID: input.ReviewID, RunID: input.RunID, ShippedID: input.ShippedID, AnswerKind: input.AnswerKind, Target: input.Target}
	// An update is the Overlord's alone: Update runs only for a board of
	// his own, proven as AFK mode's switch proves one.
	if a.Kind == "run" && slices.ContainsFunc(h.Service.Store.Snapshot().Runs, func(run Run) bool { return run.ID == a.RunID && run.Update != nil }) {
		if _, err := h.Service.overlordsBoard(r, h.Host, asked, updatingBoard); err != nil {
			h.refuse(w, http.StatusForbidden, "update", "A press of Update on a board was refused", "", err)
			return
		}
	}
	if a.Kind == "run" && slices.ContainsFunc(h.Service.Store.Snapshot().Runs, func(run Run) bool { return run.ID == a.RunID && run.Billing != nil }) {
		if _, err := h.Service.overlordsBoard(r, h.Host, asked, billingBoard); err != nil {
			h.refuse(w, http.StatusForbidden, "billing", "A GitHub billing consent run was refused", "", err)
			return
		}
	}
	// A press on a queued message that lands while the board tries it acts
	// on how that try ended.
	if (a.Kind == "message_now" || a.Kind == "message_withdraw") && a.Target != "" {
		h.Service.Store.awaitTry(r.Context(), a.Target, a.TaskID)
	}
	// A queued message's Send now asks for it where it waits, and is never
	// queued as a delivery of its own.
	if a.Kind == "message_now" {
		queued := h.queueRecord(r.Context())
		// His messages sent now as one go from the board alone, which joins
		// them only while it holds the first of them, so a first one its
		// harness or a try has taken since is refused for where it went, and
		// no key goes for it (#3339).
		if len(input.With) > 0 {
			if err := h.Service.sendQueuedNow(a.Target, a.TaskID, input.With, queued); err != nil {
				apiError(w, 409, err.Error())
				return
			}
			h.Service.wakeActions()
			h.Service.publish(nil)
			respond(w, 202, map[string]string{"status": "sending"})
			return
		}
		// One its harness holds in its own queue goes by that harness's
		// send-now key (#2332).
		if isHeld, err := h.Service.sendHeldNow(a.Target, a.TaskID, queued); isHeld {
			if err != nil {
				apiError(w, 409, err.Error())
				return
			}
			h.Service.publish(nil)
			respond(w, 202, map[string]string{"status": "sending"})
			return
		}
		// A command goes ahead of what its session's harness holds in its
		// queue, or says why it cannot (#2759).
		isSent, err := h.Service.sendCommandFirst(r.Context(), a.Target, a.TaskID, queued)
		if err != nil {
			h.Service.wakeActions()
			h.Service.publish(nil)
			apiError(w, 409, err.Error())
			return
		}
		// One the board holds is typed into its session's queue and sent now,
		// unless a command ahead of it there would run alone (#2341).
		if !isSent {
			if err := h.Service.sendQueuedNow(a.Target, a.TaskID, nil, queued); err != nil {
				apiError(w, 409, err.Error())
				return
			}
		}
		h.Service.wakeActions()
		h.Service.publish(nil)
		respond(w, 202, map[string]string{"status": "sending"})
		return
	}
	// An Edit or a Cancel of a message its harness holds in its own queue
	// takes it back out of that queue (#2332). A refusal that lasts for as
	// long as that queue stays as it is says so (#2340).
	if a.Kind == "message_withdraw" && a.Target != "" {
		if withdrawn, isHeld, err := h.Service.takeBackHeld(a, h.queueRecord(r.Context())); isHeld {
			h.Service.wakeActions()
			h.Service.publish(nil)
			if err != nil {
				var lasting lastingRefusal
				respond(w, 409, struct {
					Error     string `json:"error"`
					IsLasting bool   `json:"is_lasting,omitempty"`
				}{bounded(err.Error(), 1500), errors.As(err, &lasting)})
				return
			}
			respond(w, 202, withdrawn)
			return
		}
	}
	// A press on a card that a task on another machine raised goes to that
	// machine, whose own board takes it.
	if isElsewhere, err := h.Service.replyElsewhere(a); isElsewhere {
		if err != nil {
			apiError(w, 409, err.Error())
			return
		}
		a.Status = "queued"
		respond(w, 202, a)
		return
	}
	var err error
	if a.Kind == "review" {
		a, err = h.Service.Store.QueueReview(a, h.Service.Options.CEO)
	} else {
		a, err = h.Service.Store.Queue(a)
	}
	if err != nil {
		apiError(w, 409, err.Error())
		return
	}
	h.Service.publish(nil)
	respond(w, 202, a)
}

func (h *HTTP) task(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/tasks/"), "/")
	if len(parts) != 2 || state.ValidTaskID(parts[0]) != nil {
		apiError(w, 400, "Invalid task path")
		return
	}
	if parts[1] == "handoff" {
		h.taskHandoff(w, parts[0])
		return
	}
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, parts[0])
	if err != nil {
		apiError(w, 404, "Task metadata unavailable")
		return
	}
	if parts[1] == "agent" {
		h.agentOutput(w, r, meta, r.URL.Query().Get("node"))
		return
	}
	if parts[1] == "actions" {
		respond(w, 200, h.Service.Store.taskActions(meta.ID))
		return
	}
	if parts[1] == "activity" {
		lines, err := statusTail(h.Service.Store.Home.State, meta.ID)
		if err != nil {
			apiError(w, 503, err.Error())
			return
		}
		respond(w, 200, lines)
		return
	}
	if parts[1] == "checks" {
		lines, found, err := h.Service.localChecksLog(meta)
		switch {
		case err != nil:
			apiError(w, 503, err.Error())
		case !found:
			apiError(w, 404, "No goblins gate test run of this task is kept")
		default:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = io.WriteString(w, strings.Join(lines, "\n")+"\n")
		}
		return
	}
	if parts[1] != "files" && parts[1] != "diff" && parts[1] != "history" {
		apiError(w, 404, "Unknown task detail")
		return
	}
	rev, path := r.URL.Query().Get("revision"), r.URL.Query().Get("path")
	if len(rev) > 64 || len(path) > 4096 {
		apiError(w, 400, "Preview parameter exceeds its limit")
		return
	}
	key := meta.ID + "\x00" + meta.SpawnGen + "\x00" + parts[1] + "\x00" + rev + "\x00" + path
	h.mu.Lock()
	cached, ok := h.cache[key]
	h.mu.Unlock()
	if ok && time.Since(cached.at) < 3*time.Second {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(cached.body)
		return
	}
	select {
	case h.gitSlots <- struct{}{}:
		defer func() { <-h.gitSlots }()
	default:
		apiError(w, 503, "Preview is busy; retry shortly")
		return
	}
	var data []byte
	preview := h.Service.previewGit(meta)
	switch parts[1] {
	case "files":
		value, e := preview.Files(r.Context(), meta.Worktree, rev)
		err = e
		if err == nil {
			data, err = json.Marshal(value)
		}
	case "diff":
		value, e := preview.Diff(r.Context(), meta.Worktree, rev, path)
		err = e
		if err == nil {
			data, err = json.Marshal(value)
		}
	case "history":
		value, e := h.Service.Git.History(r.Context(), meta.Worktree)
		err = e
		if err == nil {
			data, err = json.Marshal(value)
		}
	}
	if err != nil {
		apiError(w, 422, err.Error())
		return
	}
	h.mu.Lock()
	if len(h.cache) >= 8 {
		oldest := ""
		for k, v := range h.cache {
			if oldest == "" || v.at.Before(h.cache[oldest].at) {
				oldest = k
			}
		}
		delete(h.cache, oldest)
	}
	h.cache[key] = cachedResponse{data, time.Now()}
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func statusTail(dir, id string) ([]string, error) {
	lines, err := fileTail(filepath.Join(dir, id+".status"), 80)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	return lines, err
}

// fileTail is the last keep lines of a file's last 64 KiB, redacted.
func fileTail(path string, keep int) ([]string, error) {
	f, err := fsx.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := max(int64(0), info.Size()-(64<<10))
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(redact(string(data))), "\n")
	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	if len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	return lines, nil
}

var tokenPattern = regexp.MustCompile(`(?i)(bearer\s+|(?:api[_-]?key|token|password|secret)\s*[=:]\s*["']?)[^\s"']+`)

// urlCredential and scpCredential match a username and password in a remote's
// address, and only that pair: an ssh username such as ssh://git@github.com/o/r
// and an address such as Contact:alice@example.com are ordinary text that a
// handoff or a status tail shows as it is.
var urlCredential = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^\s/@]*:[^\s/@]+)@`)
var scpCredential = regexp.MustCompile(`[^\s/:]+:[^\s/@]+@([^\s/:]+:[^\s/]+)`)

func redact(text string) string {
	return scpCredential.ReplaceAllString(urlCredential.ReplaceAllString(tokenPattern.ReplaceAllString(text, "${1}[redacted]"), "${1}[redacted]@"), "[redacted]@$1")
}
