package fleetlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// boardFile is, in a home that works for a board, that board: its private
// address on the tailnet, its name and its key, which each of its answers
// is checked against, and this machine's name as the board knows it.
const boardFile = "board.json"

// beatEvery is how often a home that works for a board tells it how it
// stands.
const beatEvery = 10 * time.Second

// Paired is the board this home works for.
type Paired struct {
	Origin  string `json:"origin"`
	Name    string `json:"name"`
	Key     []byte `json:"key"`
	Machine string `json:"machine"`
}

// client calls the board directly: a proxy in the environment reaches no
// tailnet address, and would learn the board's name.
var client = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Join pairs this home, self on the tailnet, with the board whose link
// goblins link printed, and keeps the board's key once it matches the one
// the link names. The board must be one of the owner's own machines on the
// tailnet. A nil caller calls the board directly.
func Join(ctx context.Context, dir, link string, self remoteaccess.Self, caller *http.Client) (Paired, error) {
	origin, host, token, print, err := parseLink(link)
	if err != nil {
		return Paired{}, err
	}
	if !slices.Contains(self.Peers, host) {
		return Paired{}, errors.New("the board in this link is not one of your own machines online on this machine's tailnet; sign both in to Tailscale with the same account")
	}
	key, err := deviceKey(dir)
	if err != nil {
		return Paired{}, err
	}
	call := joinCall{Token: token, Host: self.Host, Key: key.Public().(ed25519.PublicKey), Proof: sign(key, "goblins-join", token, self.Host)}
	body, err := json.Marshal(call)
	if err != nil {
		return Paired{}, err
	}
	data, signature, err := post(ctx, caller, origin+remoteaccess.LinkPath+"join", nil, body)
	if err != nil {
		return Paired{}, err
	}
	var joined joinAnswer
	if json.Unmarshal(data, &joined) != nil || fingerprint(joined.Key) != print || joined.Host != host || !signedBy(joined.Key, signature, "goblins-answer", call.Proof, bodyHash(data)) {
		return Paired{}, errors.New("the board answered with another key than its link names, so this machine kept nothing; run goblins link remove " + shortName(self.Host) + " on the board's PC")
	}
	paired := Paired{Origin: origin, Name: joined.Name, Key: joined.Key, Machine: shortName(self.Host)}
	data, err = json.Marshal(paired)
	if err != nil {
		return Paired{}, err
	}
	return paired, fsx.AtomicWriteFile(filepath.Join(dir, boardFile), data)
}

// Worker is a home's side of its link with the board it works for. Read
// says how this home stands.
type Worker struct {
	Dir    string
	Read   func() Reading
	Now    func() time.Time
	Caller *http.Client
}

// Run beats now and every beatEvery until ctx ends, while this home works
// for a board, so it joins without a restart. It says each new failure
// once, and when the board hears it again.
func (w *Worker) Run(ctx context.Context, say func(string)) {
	tick := time.NewTicker(beatEvery)
	defer tick.Stop()
	last := ""
	for {
		problem := ""
		if err := w.Beat(ctx); err != nil {
			problem = err.Error()
		}
		switch {
		case problem != "" && problem != last:
			say("link: the board did not hear this machine: " + problem)
		case problem == "" && last != "":
			say("link: the board hears this machine again")
		}
		last = problem
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Beat tells the board this home works for how it stands. A home that
// works for no board does nothing.
func (w *Worker) Beat(ctx context.Context) error {
	data, err := fsx.ReadFile(filepath.Join(w.Dir, boardFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var paired Paired
	if err := json.Unmarshal(data, &paired); err != nil {
		return fmt.Errorf("the board this machine works for cannot be read; run goblins join with a new link: %w", err)
	}
	body, err := json.Marshal(w.Read())
	if err != nil {
		return err
	}
	_, err = w.call(ctx, paired, "beat", body)
	return err
}

// call sends body to the board's name call, signed with this home's key,
// and returns the board's answer once the board's key signed it.
func (w *Worker) call(ctx context.Context, paired Paired, name string, body []byte) ([]byte, error) {
	key, err := deviceKey(w.Dir)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	path := remoteaccess.LinkPath + name
	at := strconv.FormatInt(now().Unix(), 10)
	signature := sign(key, "goblins-call", "POST", path, at, bodyHash(body))
	headers := map[string]string{machineHeader: paired.Machine, signedAtHeader: at, signatureHeader: signature}
	data, answered, err := post(ctx, w.Caller, paired.Origin+path, headers, body)
	if err != nil {
		return nil, err
	}
	if !signedBy(paired.Key, answered, "goblins-answer", signature, bodyHash(data)) {
		return nil, errors.New("the board's answer was not signed with its key")
	}
	return data, nil
}

// post sends body to url and returns the answer and its signature, or the
// board's refusal in its own words.
func post(ctx context.Context, caller *http.Client, url string, headers map[string]string, body []byte) ([]byte, string, error) {
	if caller == nil {
		caller = client
	}
	request, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := caller.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("the board is out of reach: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxBody {
		return nil, "", errors.New("the board's answer is too large")
	}
	if response.StatusCode != http.StatusOK {
		said := strings.TrimSpace(string(data))
		if len(said) > 300 || said == "" {
			said = response.Status
		}
		return nil, "", errors.New(said)
	}
	return data, response.Header.Get(signatureHeader), nil
}
