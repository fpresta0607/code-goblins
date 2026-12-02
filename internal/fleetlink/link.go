package fleetlink

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// LinkLife is how long a link goblins link prints pairs a machine.
const LinkLife = 10 * time.Minute

// linksDir holds one file per link printed, named by its token's hash, so
// the token itself is never written. Pairing renames it .used, which only
// one call can do, so a link pairs one machine once.
const linksDir = "links"

// linksKept is how long a link's file stays after it expired, so a link
// used again within it is told it was used rather than that it is unknown.
const linksKept = 24 * time.Hour

var (
	errLinkExpired = errors.New("this link expired; run goblins link again on the board's PC and use the new link within ten minutes")
	errLinkUsed    = errors.New("this link paired a machine already; run goblins link again on the board's PC for a new one")
	errLinkUnknown = errors.New("this link is not one this board made; copy the whole link goblins link printed")
)

type pendingLink struct {
	Expires time.Time `json:"expires"`
}

// NewLink makes a one-use link that pairs one machine with this board
// within LinkLife, at origin, the board's private address on the owner's
// tailnet. It names the board's key, which the joining machine checks the
// board's answer against.
func (b *Board) NewLink(origin string) (string, error) {
	key, err := deviceKey(b.Dir)
	if err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	dir := filepath.Join(b.Dir, linksDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b.forgetOldLinks(dir)
	data, err := json.Marshal(pendingLink{Expires: b.now().Add(LinkLife).UTC()})
	if err != nil {
		return "", err
	}
	if err := fsx.AtomicWriteFile(filepath.Join(dir, bodyHash([]byte(token))), data); err != nil {
		return "", err
	}
	return origin + remoteaccess.LinkPath + "join#" + token + "." + fingerprint(key.Public().(ed25519.PublicKey)), nil
}

// forgetOldLinks removes the files of links that expired more than
// linksKept ago. One it cannot read or remove stays for the next link.
func (b *Board) forgetOldLinks(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		var link pendingLink
		if data, err := fsx.ReadFile(path); err == nil && json.Unmarshal(data, &link) == nil && b.now().Sub(link.Expires) > linksKept {
			_ = os.Remove(path)
		}
	}
}

// redeem uses the link token names, once, while it has not expired.
func (b *Board) redeem(token string) error {
	path := filepath.Join(b.Dir, linksDir, bodyHash([]byte(token)))
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(path + ".used"); err == nil {
			return errLinkUsed
		}
		return errLinkUnknown
	}
	if err != nil {
		return err
	}
	var link pendingLink
	if json.Unmarshal(data, &link) != nil {
		return errLinkUnknown
	}
	if !b.now().Before(link.Expires) {
		return errLinkExpired
	}
	if err := os.Rename(path, path+".used"); errors.Is(err, os.ErrNotExist) {
		return errLinkUsed
	} else if err != nil {
		return err
	}
	return nil
}

// parseLink reads a link goblins link printed: the board's private origin
// on the tailnet, the link's token and the fingerprint of the board's key.
func parseLink(link string) (origin, host, token, print string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	bad := fmt.Errorf("%q is not a link goblins link printed; copy the whole link", link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Path != remoteaccess.LinkPath+"join" {
		return "", "", "", "", bad
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || port != strconv.Itoa(remoteaccess.Port) || !strings.HasSuffix(host, ".ts.net") {
		return "", "", "", "", bad
	}
	token, print, ok := strings.Cut(u.Fragment, ".")
	if !ok || token == "" || print == "" {
		return "", "", "", "", bad
	}
	return "https://" + u.Host, strings.ToLower(host), token, print, nil
}
