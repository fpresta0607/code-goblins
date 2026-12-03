package supervisor

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/axi"
)

// closedPagePolicy keeps a closed page read-only: its scripts run, so its
// figures draw, but in an origin of its own that reaches nothing of the
// board's and submits no form, and its links still open.
const closedPagePolicy = "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; frame-ancestors 'self'"

// closedPageBanner says a closed page is closed. It goes before the page's
// closing body tag, never inside its scripts, and moves itself to the top.
const closedPageBanner = `<div role="status" data-closed-review style="position:sticky;top:0;z-index:2147483647;margin:0;padding:10px 16px;background:#10151c;color:#f0fdfa;border-bottom:1px solid #29373d;font:600 14px/1.4 system-ui,sans-serif">This review is closed: you are reading its last version, and nothing here reaches an agent.</div><script>document.body.prepend(document.currentScript.previousElementSibling)</script>`

// scrawlLink opens a Scrawl link the board shows, from a chat, a card or a
// terminal. A session lavish-axi has ended shows its last saved version here,
// read-only, from the review server's export, which opens no review window
// and starts no agent session (#3236). A live session, one reopened with
// goblins review --reopen included, opens where it is served: from the phone
// through the private Scrawl route, and on this PC at its own address.
func (h *HTTP) scrawlLink(w http.ResponseWriter, r *http.Request) {
	link := r.URL.Query().Get("url")
	w.Header().Set("Cache-Control", "no-store")
	// A state file lavish-axi is rewriting reads as no session, so the link
	// opens where it is served, as it did before closed pages were shown.
	if session, found, err := (axi.Lavish{}).SessionAt(link); err == nil && found && session.Status == "ended" {
		h.closedPage(w, r, link)
		return
	}
	if offMachine(r, h.Host) != "" {
		h.remoteScrawlLink(w, r)
		return
	}
	if !isLocalScrawlLink(link) {
		http.Error(w, "This is not a Scrawl review link on this PC", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, link, http.StatusTemporaryRedirect)
}

// closedPage serves the export of the closed page at link with the line that
// says it is closed, asked of the review server on this PC alone: on this PC
// the one its loopback link names, and from the phone the Scrawl server
// remote access serves, once remote access has checked the link.
func (h *HTTP) closedPage(w http.ResponseWriter, r *http.Request, link string) {
	local := link
	if offMachine(r, h.Host) != "" {
		manager := h.Service.Options.RemoteAccess
		if manager == nil {
			apiError(w, http.StatusConflict, "Remote access is unavailable")
			return
		}
		var err error
		if local, err = manager.LocalScrawlLink(r.Context(), link); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	} else if !isLocalScrawlLink(link) {
		http.Error(w, "This is not a Scrawl review link on this PC", http.StatusBadRequest)
		return
	}
	var page []byte
	err := pageExport(r.Context(), local, func(export io.Reader) (err error) {
		page, err = io.ReadAll(export)
		return err
	})
	if err != nil {
		http.Error(w, "The closed review cannot be shown; check that Scrawl is running on this PC", http.StatusBadGateway)
		return
	}
	end := bytes.LastIndex(bytes.ToLower(page), []byte("</body"))
	if end < 0 {
		end = len(page)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", closedPagePolicy)
	_, _ = w.Write(bytes.Join([][]byte{page[:end], []byte(closedPageBanner), page[end:]}, nil))
}

// isLocalScrawlLink says whether link is a review session's address on this
// PC's loopback, the only place a link opened on this PC is sent.
func isLocalScrawlLink(link string) bool {
	page, err := url.Parse(link)
	if err != nil || page.Scheme != "http" || page.User != nil {
		return false
	}
	key, isSession := strings.CutPrefix(page.Path, "/session/")
	host := page.Hostname()
	ip := net.ParseIP(host)
	return isSession && key != "" && (host == "localhost" || ip != nil && ip.IsLoopback())
}
