package supervisor

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const (
	// credentialLifetime is how long a request waits for the Overlord's save.
	credentialLifetime = 24 * time.Hour
	// closedCredentialRetention is how long a saved or expired request stays
	// listed.
	closedCredentialRetention = 7 * 24 * time.Hour
	// maxCredentialRequests bounds the list; an open request is never dropped
	// to make room.
	maxCredentialRequests = 64
	// maxCredentialNames is the most names one request asks for, secret and
	// plain together.
	maxCredentialNames = 10
	// maxCredentialLabel is the longest label of an input.
	maxCredentialLabel = 60
	// maxCredentialSteps is the most steps a request gives for getting its
	// values, and maxCredentialStep the longest one.
	maxCredentialSteps = 8
	maxCredentialStep  = 200
	// maxCredentialValue bounds one value and maxCredentialBody one save.
	maxCredentialValue = 16 << 10
	maxCredentialBody  = 64 << 10
	// credentialTerminalTries is how many times a request's terminal asks for
	// a value goblins auth store refuses.
	credentialTerminalTries = 3
	// credentialRefreshTimeout bounds the refresh a save starts.
	credentialRefreshTimeout = 2 * time.Minute
	// credentialInbox is where a goblin's request waits for the supervisor.
	credentialInbox = "credential-requests-inbox"
)

// credentialID is the ID goblins auth request gives a request.
var credentialID = regexp.MustCompile(`^cred-[0-9a-f]{16}$`)

// CredentialRequest is the card for a step only the Overlord can take: the
// page to open, the steps to take there, and only the inputs he must enter.
// It never holds a secret: he pastes each one on the request's card on the
// board, and the board stores it straight into the project's scope of the
// credential store, the way goblins auth store does. A plain value, such as an
// account's email, goes back to the goblin instead. Each name takes one save,
// and the request closes once every input is in, on his Done when it asks
// for none, when the asker sees the step done, or when he dismisses it or
// the asker withdraws it, and expires after a day.
type CredentialRequest struct {
	ID string `json:"id"`
	// Generation is minted when the board takes the request, and a save must
	// name it, so a card for an earlier request never saves into this one.
	Generation string `json:"generation"`
	// Identity is the asker's: the registered CEO's, or the goblin's task
	// generation and terminal, and By says which of the two asked.
	Identity string `json:"identity"`
	By       string `json:"by"`
	// Task is the goblin that needs the values: the asker, or the goblin the
	// CEO asked for.
	Task           string `json:"task,omitempty"`
	Project        string `json:"project"`
	TaskGeneration string `json:"task_generation,omitempty"`
	GrantService   string `json:"grant_service,omitempty"`
	// Repository is the checkout the project scope is named for, when it is
	// on this machine.
	Repository string `json:"repository,omitempty"`
	// EnvFile is a local env file at the root of Repository, such as
	// .env.docker.local, where each saved value is also set, beside the scope.
	EnvFile string `json:"env_file,omitempty"`
	// Names are the secrets the card asks for, which go into the vault, and
	// Plain the values that go back to the goblin.
	Names []string `json:"names"`
	Plain []string `json:"plain,omitempty"`
	// Labels say in a few words what each input is, by its name.
	Labels map[string]string `json:"labels,omitempty"`
	Why    string            `json:"why"`
	Link   string            `json:"link,omitempty"`
	// Steps say how to get the values, in order, for the card's header.
	Steps []string `json:"steps,omitempty"`
	// Mail is a message the card gives him to send himself, such as an email.
	Mail *Mail `json:"mail,omitempty"`
	// Window says the step happens inside the goblin's own browser, which the
	// card's Take control opens at the link and shows on its screen;
	// WindowState is "" while the button is offered, "requested" once he
	// pressed it and "open" once the browser is his on the card's screen.
	Window      bool   `json:"window,omitempty"`
	WindowState string `json:"window_state,omitempty"`
	// Values are the plain values he entered, for the goblin's wait to read
	// from the board's record. The board's snapshot never carries them, only
	// Received, the names that arrived.
	Values   map[string]string `json:"values,omitempty"`
	Received []string          `json:"received,omitempty"`
	// Existing are the names the scope already held a value for when the
	// board last looked, which a save replaces only once confirmed.
	Existing []string `json:"existing,omitempty"`
	// Held are the names the scope held when the card was filed: each one the
	// asker wants replaced, so the card asks for it until a new value is
	// saved. A name stored after filing, by any route, counts as done. It is
	// nil only on a card filed before the board kept it.
	Held  []string         `json:"held"`
	Hints []CredentialHint `json:"hints,omitempty"`
	// Services are the services of the project's auth.json that read each
	// name, beside the project's goblins, whose auth.ps1 carries the scope.
	Services map[string][]string `json:"services,omitempty"`
	// State is open, saved once every input is in, done once he pressed Done
	// or the asker saw the step done, dismissed, withdrawn or expired.
	State    string   `json:"state"`
	Saved    []string `json:"saved,omitempty"`
	Replaced []string `json:"replaced,omitempty"`
	// Typed are the saved names typed in the card's terminal.
	Typed []string `json:"typed,omitempty"`
	// Fetched are the saved names a fetch read from the request's key page.
	Fetched []string `json:"fetched,omitempty"`
	// Fetch is what the card offers to fetch, for a request of a goblin
	// whose keys a reviewed key page shows.
	Fetch *CredentialFetch `json:"fetch,omitempty"`
	// Written are the saved names also set in EnvFile.
	Written []string `json:"written,omitempty"`
	// Told are the running goblins told to re-source their credentials.
	Told      []string   `json:"told,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// CredentialHint is a name's format hint from its project's auth.json: how
// its value is expected to start, and advice for values that start a
// certain way. The card warns with it and never refuses a value for it.
type CredentialHint struct {
	Name     string               `json:"name"`
	Prefixes []string             `json:"prefixes,omitempty"`
	Warn     []auth.FormatWarning `json:"warn,omitempty"`
}

func (r CredentialRequest) clone() CredentialRequest {
	r.Names, r.Plain, r.Steps, r.Existing, r.Held, r.Hints = slices.Clone(r.Names), slices.Clone(r.Plain), slices.Clone(r.Steps), slices.Clone(r.Existing), slices.Clone(r.Held), slices.Clone(r.Hints)
	r.Saved, r.Replaced, r.Told, r.Typed, r.Fetched, r.Written, r.Received = slices.Clone(r.Saved), slices.Clone(r.Replaced), slices.Clone(r.Told), slices.Clone(r.Typed), slices.Clone(r.Fetched), slices.Clone(r.Written), slices.Clone(r.Received)
	r.Labels, r.Values = maps.Clone(r.Labels), maps.Clone(r.Values)
	if r.Services != nil {
		services := make(map[string][]string, len(r.Services))
		for name, users := range r.Services {
			services[name] = slices.Clone(users)
		}
		r.Services = services
	}
	if r.ClosedAt != nil {
		closed := *r.ClosedAt
		r.ClosedAt = &closed
	}
	if r.Fetch != nil {
		fetch := *r.Fetch
		fetch.Names = slices.Clone(r.Fetch.Names)
		r.Fetch = &fetch
	}
	if r.Mail != nil {
		mail := *r.Mail
		r.Mail = &mail
	}
	return r
}

// sameCredentialRequest reports whether two filings ask the same thing, so a
// retry of one changes nothing.
func sameCredentialRequest(a, b CredentialRequest) bool {
	return a.Identity == b.Identity && a.By == b.By && a.Task == b.Task && a.TaskGeneration == b.TaskGeneration && a.GrantService == b.GrantService && a.Project == b.Project && a.Repository == b.Repository && a.EnvFile == b.EnvFile && slices.Equal(a.Names, b.Names) && slices.Equal(a.Plain, b.Plain) && maps.Equal(a.Labels, b.Labels) && a.Why == b.Why && a.Link == b.Link && slices.Equal(a.Steps, b.Steps) && sameMail(a.Mail, b.Mail) && a.Window == b.Window
}

// inputs are every name a request asks for: its secrets, then its plain
// values.
func (r CredentialRequest) inputs() []string {
	return slices.Concat(r.Names, r.Plain)
}

// validCredentialRequest refuses a request without its ID and asker, and
// whatever CredentialRequestProblem refuses.
func validCredentialRequest(r CredentialRequest) error {
	switch {
	case !credentialID.MatchString(r.ID):
		return errors.New("a credential request needs an ID of cred- and 16 hexadecimal digits")
	case len(r.Identity) != 64:
		return errors.New("a credential request needs its asker's identity")
	case r.By != "ceo" && r.By != "goblin":
		return errors.New("a credential request is asked by the CEO or a goblin")
	case r.By == "goblin" && r.Task == "":
		return errors.New("a goblin's credential request names its task")
	}
	return CredentialRequestProblem(r)
}

// CredentialRequestProblem refuses anything but names, their labels, a
// reason, a page to open, the steps to take there and a message to send. A
// card asks for at least one input, gives a page, a step or a message. A
// name, a label, a reason, a link, a step or a message shaped like a
// credential value is refused, and no refusal repeats what it refused. A
// window is the goblin's own browser, so it needs the goblin and the page to
// show in it.
func CredentialRequestProblem(r CredentialRequest) error {
	inputs := r.inputs()
	switch {
	case r.Task != "" && state.ValidTaskID(r.Task) != nil:
		return errors.New("a credential request's task is not a task ID")
	case auth.SecretShape(r.Task) != "":
		return errors.New("a credential request's task looks like a credential value, not a task ID")
	case !auth.ValidProjectName(r.Project):
		return errors.New("a credential request needs a project scope")
	case r.Repository != "" && (!filepath.IsAbs(r.Repository) || filepath.Clean(r.Repository) != r.Repository || len(r.Repository) > 1024 || strings.ContainsFunc(r.Repository, unicode.IsControl) || auth.ProjectName(r.Repository) != r.Project):
		return errors.New("a credential request's repository is the absolute path of the checkout its scope is named for")
	case r.EnvFile != "" && r.Repository == "":
		return errors.New("an env file needs the project's checkout on this machine")
	case r.EnvFile != "" && envFileNameProblem(r.EnvFile) != nil:
		return envFileNameProblem(r.EnvFile)
	case len(inputs) > maxCredentialNames:
		return fmt.Errorf("a credential request asks for at most %d names", maxCredentialNames)
	case r.GrantService != "" && (r.Task == "" || len(inputs) > 0 || r.Link != "" || len(r.Steps) > 0 || r.Mail != nil || r.Window || r.EnvFile != ""):
		return errors.New("a grant card names one task and service, with no inputs or browser steps")
	case r.GrantService != "" && (len(r.GrantService) > 100 || strings.ContainsAny(r.GrantService, " \t\r\n") || auth.SecretShape(r.GrantService) != ""):
		return errors.New("a grant card takes a service name, never a credential value")
	case len(inputs) == 0 && r.Link == "" && len(r.Steps) == 0 && r.Mail == nil && r.GrantService == "":
		return errors.New("a card asks for a name, gives a page to open, a step or a message to send")
	case r.Window && (r.Task == "" || r.Link == ""):
		return errors.New("a card's window is its goblin's own browser, so it names the goblin's task and the page to show")
	}
	for index, name := range inputs {
		if shape := auth.SecretShape(name); shape != "" {
			return fmt.Errorf("name %d looks like a credential value, not a name: %s; a request takes names only", index+1, shape)
		}
		if !auth.ValidEnvName(name) {
			return fmt.Errorf("name %d is not an environment variable name", index+1)
		}
		if slices.Index(inputs, name) != index {
			return fmt.Errorf("name %d is asked for twice", index+1)
		}
	}
	for name, label := range r.Labels {
		if !slices.Contains(inputs, name) {
			return errors.New("a label names an input the card does not ask for")
		}
		if strings.TrimSpace(label) == "" || len(label) > maxCredentialLabel || strings.ContainsFunc(label, unicode.IsControl) {
			return fmt.Errorf("the label of %s is not a few words of at most %d characters", name, maxCredentialLabel)
		}
		for word, text := range strings.Fields(label) {
			if shape := auth.SecretShape(text); shape != "" {
				return fmt.Errorf("word %d of the label of %s looks like a credential value: %s", word+1, name, shape)
			}
		}
	}
	why := strings.TrimSpace(r.Why)
	if why == "" || len(r.Why) > 300 || strings.ContainsFunc(r.Why, unicode.IsControl) {
		return errors.New("a credential request says what the values are for in one line of at most 300 characters")
	}
	for index, word := range strings.Fields(why) {
		if shape := auth.SecretShape(word); shape != "" {
			return fmt.Errorf("word %d of the reason looks like a credential value: %s", index+1, shape)
		}
	}
	if len(r.Steps) > maxCredentialSteps {
		return fmt.Errorf("a credential request gives at most %d steps", maxCredentialSteps)
	}
	for index, step := range r.Steps {
		if strings.TrimSpace(step) == "" || len(step) > maxCredentialStep || strings.ContainsFunc(step, unicode.IsControl) {
			return fmt.Errorf("step %d is not one line of at most %d characters", index+1, maxCredentialStep)
		}
		for word, text := range strings.Fields(step) {
			if shape := auth.SecretShape(text); shape != "" {
				return fmt.Errorf("word %d of step %d looks like a credential value: %s", word+1, index+1, shape)
			}
		}
	}
	if err := mailProblem(r.Mail); err != nil {
		return err
	}
	if r.Link != "" {
		return validCredentialLink(r.Link)
	}
	return nil
}

// validCredentialLink takes a plain https page: no credentials, query or
// fragment, and nothing in its path shaped like a value.
func validCredentialLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || len(link) > 500 || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(link, "?") || strings.HasSuffix(link, "#") {
		return errors.New("a credential request's link is an https page of at most 500 characters with no credentials, query or fragment")
	}
	for index, segment := range strings.Split(u.Path, "/") {
		if shape := auth.SecretShape(segment); shape != "" {
			return fmt.Errorf("part %d of the link's path looks like a credential value: %s", index, shape)
		}
	}
	return nil
}

// FileCredentialRequest files r from the asker's own process: a goblin for
// its own task, proven from inside its terminal as goblins notify proves it, goes
// through the inbox the supervisor reads; anyone else must be the registered
// CEO, whom the supervisor proves over its pipe. It returns the request as
// filed, with its ID.
func FileCredentialRequest(h home.Home, r CredentialRequest) (CredentialRequest, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return r, err
	}
	r.ID = "cred-" + hex.EncodeToString(random[:])
	if r.Task != "" {
		if meta, err := state.ReadTaskMeta(h.State, r.Task); err == nil {
			r.TaskGeneration = meta.SpawnGen
		}
		if meta, goblinErr := goblinAsker(h.State, r.Task); goblinErr == nil {
			r.Identity, r.By = goblinIdentity(meta), "goblin"
			return r, spoolCredentialRequest(h.State, r)
		} else if !RunsUnderRegisteredCEO(h.State) {
			return r, fmt.Errorf("only the goblin of %s, from its own terminal, or the registered CEO can ask for credentials for it: %w", r.Task, goblinErr)
		}
	}
	identity, release, err := (&CEOConnection{State: h.State}).CallerIdentity()
	if err != nil {
		return r, fmt.Errorf("only the registered CEO, or a goblin naming its own task with --task, can ask for credentials: %w", err)
	}
	defer release()
	r.Identity, r.By = identity, "ceo"
	if err := validCredentialRequest(r); err != nil {
		return r, err
	}
	return r, sendPipeRequest(h.State, runPipeRequest{Kind: "credential", Credential: &r})
}

func spoolCredentialRequest(stateDir string, r CredentialRequest) error {
	if err := validCredentialRequest(r); err != nil {
		return err
	}
	dir := filepath.Join(stateDir, credentialInbox)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err != nil {
		return err
	} else if len(entries) >= maxCredentialRequests {
		return errors.New("the credential request inbox is full")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(r.ID))
	return fsx.AtomicWriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), data)
}

// ingestCredentialRequests takes each goblin's request from the inbox once
// its task is still the generation that asked. A request in the inbox that
// speaks for the CEO is refused: the CEO's come only over the pipe.
func (s *Service) ingestCredentialRequests() error {
	dir := filepath.Join(s.Store.Home.State, credentialInbox)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries[:min(len(entries), maxCredentialRequests)] {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		var r CredentialRequest
		var invalid error
		if info, err := entry.Info(); err != nil {
			return err
		} else if info.Size() > 16<<10 {
			invalid = errors.New("the request exceeds its size limit")
		} else if data, err := fsx.ReadFile(path); err != nil {
			return err
		} else if json.Unmarshal(data, &r) != nil {
			invalid = errors.New("the request is not valid JSON")
		}
		if invalid == nil && r.By != "goblin" {
			invalid = errFromInbox
		}
		if invalid == nil {
			if meta, err := state.ReadTaskMeta(s.Store.Home.State, r.Task); err != nil || goblinIdentity(meta) != r.Identity {
				invalid = errors.New("the goblin that asked restarted or ended")
			} else if r.EnvFile != "" && !fsx.EqualPath(filepath.Clean(meta.Project), filepath.Clean(r.Repository)) {
				// A goblin could otherwise have a value it does not hold
				// written into a file it can read.
				invalid = errors.New("a goblin's request may name an env file only in its own task's checkout")
			}
		}
		if invalid == nil {
			_, invalid = s.acceptCredentialRequest(r)
		}
		if errors.Is(invalid, ErrStorage) {
			return invalid
		}
		if errors.Is(invalid, ErrDeferred) {
			continue
		}
		if invalid != nil {
			s.Store.mu.Lock()
			s.Store.issue("Credential request refused: " + bounded(invalid.Error(), 300))
			err := s.Store.save()
			s.Store.mu.Unlock()
			if err != nil {
				return err
			}
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// acceptCredentialRequest puts a proven asker's request on the board under a
// fresh generation, with the names its scope already holds and each name's
// format hint, open for a day. It refuses a request for names whose scope the
// credential store cannot list.
func (s *Service) acceptCredentialRequest(r CredentialRequest) (CredentialRequest, error) {
	r.Existing, r.Held, r.Hints, r.Services, r.Saved, r.Replaced, r.Told, r.Typed, r.Fetched, r.Written, r.Reason, r.ClosedAt, r.Fetch = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil
	r.WindowState, r.Values, r.Received = "", nil, nil
	if err := validCredentialRequest(r); err != nil {
		return r, err
	}
	if r.Task != "" && r.TaskGeneration == "" {
		if meta, err := state.ReadTaskMeta(s.Store.Home.State, r.Task); err == nil {
			r.TaskGeneration = meta.SpawnGen
		}
	}
	if r.GrantService != "" {
		if _, err := s.credentialGrantTask(r); err != nil {
			return r, err
		}
		manifest, err := auth.LoadManifest(s.Store.Home.Data, r.Project)
		if err != nil {
			return r, err
		}
		if len(manifest.Grant(auth.Need{Services: []string{r.GrantService}}).Unknown) > 0 {
			return r, errors.New("the task's project does not declare that service")
		}
	}
	if r.EnvFile != "" {
		if err := EnvFileProblem(context.Background(), r.Repository, r.EnvFile); err != nil {
			return r, err
		}
	}
	var generation [16]byte
	if _, err := rand.Read(generation[:]); err != nil {
		return r, err
	}
	r.Generation = hex.EncodeToString(generation[:])
	// Held is never nil on a card filed now, which tells it apart from one
	// filed before the board kept it (see Open).
	r.Held = []string{}
	if len(r.Names) > 0 {
		if s.Options.Credentials == nil {
			return r, errors.New("no credential store is configured, so the names its scope holds cannot be listed")
		}
		store, err := s.Options.Credentials()
		if err != nil {
			return r, fmt.Errorf("the credential store cannot be opened to list the names its scope holds: %s", bounded(err.Error(), 300))
		}
		existing, err := storedNames(store, r.Project, r.Names)
		if err != nil {
			return r, fmt.Errorf("the credential store cannot be listed for the names its scope holds: %s", bounded(err.Error(), 300))
		}
		r.Existing, r.Held = existing, append(r.Held, existing...)
	}
	if manifest, err := auth.LoadManifest(s.Store.Home.Data, r.Project); err == nil {
		for _, name := range r.Names {
			if format, found := manifest.FormatFor(name); found {
				r.Hints = append(r.Hints, CredentialHint{Name: name, Prefixes: format.Prefixes, Warn: format.Warn})
			}
			for _, service := range manifest.Services {
				reads := slices.Contains(service.Env, name)
				for _, aliases := range service.Aliases {
					reads = reads || slices.Contains(aliases, name)
				}
				if reads {
					if r.Services == nil {
						r.Services = map[string][]string{}
					}
					r.Services[name] = append(r.Services[name], service.Name)
				}
			}
		}
	}
	// A fetch acts for a goblin's grant, so only a request a goblin needs
	// offers one.
	if r.Task != "" && s.browsers != nil {
		r.Fetch = s.browsers.fetchOffer(r.Link, r.Names, r.Project)
	}
	now := time.Now().UTC()
	r.State, r.CreatedAt, r.ExpiresAt = "open", now, now.Add(credentialLifetime)
	return s.Store.acceptCredential(r)
}

// storedNames are the names a scope already holds a value for, read from the
// store's listing, which never returns a value.
func storedNames(store auth.Store, project string, names []string) ([]string, error) {
	keys, err := store.Keys()
	if err != nil {
		return nil, err
	}
	var stored []string
	for _, name := range names {
		if slices.Contains(keys, auth.Key{Project: project, Name: name}) {
			stored = append(stored, name)
		}
	}
	return stored, nil
}

func (s *Store) acceptCredential(r CredentialRequest) (CredentialRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.db.Credentials, func(prior CredentialRequest) bool { return prior.ID == r.ID }); i >= 0 {
		if !sameCredentialRequest(s.db.Credentials[i], r) {
			return r, errors.New("credential request ID already used")
		}
		return s.db.Credentials[i].clone(), nil
	}
	// A card that asks for nothing is told apart by what it is for.
	if i := slices.IndexFunc(s.db.Credentials, func(prior CredentialRequest) bool {
		return prior.State == "open" && prior.Identity == r.Identity && prior.Project == r.Project && slices.Equal(prior.Names, r.Names) && slices.Equal(prior.Plain, r.Plain) && (len(r.inputs()) > 0 || prior.Why == r.Why)
	}); i >= 0 {
		return r, fmt.Errorf("a request for these names in %s is already open: %s", r.Project, s.db.Credentials[i].ID)
	}
	if len(s.db.Credentials) >= maxCredentialRequests {
		closed := slices.IndexFunc(s.db.Credentials, func(old CredentialRequest) bool { return old.State != "open" })
		if closed < 0 {
			return r, fmt.Errorf("%w: the board already holds %d open credential requests", ErrDeferred, maxCredentialRequests)
		}
		s.db.Credentials = slices.Delete(s.db.Credentials, closed, closed+1)
	}
	s.db.Credentials = append(s.db.Credentials, r.clone())
	return r, s.save()
}

func (s *Store) credential(id string) (CredentialRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Credentials, func(r CredentialRequest) bool { return r.ID == id })
	if i < 0 {
		return CredentialRequest{}, false
	}
	return s.db.Credentials[i].clone(), true
}

// updateCredential changes one request under the store lock and saves it.
func (s *Store) updateCredential(id string, change func(*CredentialRequest)) (CredentialRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.db.Credentials, func(r CredentialRequest) bool { return r.ID == id })
	if i < 0 {
		return CredentialRequest{}, fmt.Errorf("credential request %s is gone", id)
	}
	change(&s.db.Credentials[i])
	return s.db.Credentials[i].clone(), s.save()
}

// credentialSave is what a request's card posts: the request it answers, a
// value for each name the Overlord filled, and the names he confirmed
// replacing. It is the one body the board takes a secret value in. A fetch
// saves the values it read from the key page the same way, which no card
// can say it did.
type credentialSave struct {
	ID         string            `json:"id"`
	Generation string            `json:"generation"`
	Values     map[string]string `json:"values"`
	Replace    []string          `json:"replace"`
	// NotSecret names the plain fields whose values he says are no secret,
	// so a value shaped like a key goes to the goblin anyway. A secret key is
	// refused all the same.
	NotSecret []string `json:"not_secret"`
	isFetched bool
}

// credentialOutcome is a save's answer: names and states, never a value.
type credentialOutcome struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	Saved    []string `json:"saved"`
	Replaced []string `json:"replaced"`
	Received []string `json:"received"`
}

// credentialRefusal is a save the board did not take, with the status the
// card reads and, for names already stored, the names to confirm replacing.
type credentialRefusal struct {
	status   int
	Message  string   `json:"error"`
	Existing []string `json:"existing,omitempty"`
	// LooksLikeKey says a plain value was refused for its shape, so the card
	// can offer him to say it is no secret.
	LooksLikeKey bool `json:"looks_like_key,omitempty"`
}

func (r credentialRefusal) Error() string { return r.Message }

// proxyHeader reports a header a proxy adds on the way to the board, such as
// Tailscale serve's forwarding and identity headers.
func proxyHeader(name string) bool {
	name = http.CanonicalHeaderKey(name)
	return name == "Forwarded" || name == "Via" || name == "X-Real-Ip" || strings.HasPrefix(name, "X-Forwarded-") || strings.HasPrefix(name, "Tailscale-")
}

// loopbackProblem refuses a save that did not come from the board's own page
// on this machine: its Host names 127.0.0.1, localhost or ::1 with the
// board's port, its peer is this machine, and no proxy handled it. A board
// shared through Tailscale serve reaches the same port on this machine, so the
// proxy's headers are what tell it apart.
func loopbackProblem(r *http.Request, board string) string {
	switch offMachine(r, board) {
	case "":
		return ""
	case "proxy":
		return "This save came through a proxy, and the board takes values only from its own page on this PC; use the terminal command on the card."
	default:
		return "The board takes values only from its own page on this PC, at 127.0.0.1; use the terminal command on the card."
	}
}

// offMachine says how a request did not come from the board's own page on
// this machine, or "" when it did: "remote" when its Host or its peer is not
// this machine, "proxy" when a proxy handled it.
func offMachine(r *http.Request, board string) string {
	host, port, err := net.SplitHostPort(r.Host)
	_, boardPort, boardErr := net.SplitHostPort(board)
	if err != nil || boardErr != nil || port != boardPort || host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return "remote"
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(peer); err != nil || ip == nil || !ip.IsLoopback() {
		return "remote"
	}
	for name := range r.Header {
		if proxyHeader(name) {
			return "proxy"
		}
	}
	return ""
}

// saveCredentials takes a request card's values. Nothing about the body is
// ever logged or repeated: a refusal names names only, and a panic answers
// with a fixed message and logs nothing.
func (h *HTTP) saveCredentials(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if recover() != nil {
			apiError(w, http.StatusInternalServerError, "The credentials could not be saved.")
		}
	}()
	if problem := loopbackProblem(r, h.Host); problem != "" {
		apiError(w, http.StatusForbidden, problem)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		apiError(w, http.StatusUnsupportedMediaType, "JSON required")
		return
	}
	var input credentialSave
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCredentialBody))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		apiError(w, http.StatusBadRequest, "Send one save: the request's ID and generation, and a value for each name.")
		return
	}
	if card, found := h.Service.Store.credential(input.ID); found && card.TaskGeneration != "" && slices.ContainsFunc(card.Names, func(name string) bool { _, hasValue := input.Values[name]; return hasValue }) {
		if _, err := h.Service.overlordsBoard(r, h.Host, time.Now(), grantingBoard); err != nil {
			h.refuse(w, http.StatusForbidden, "credentials", "A task credential save on a board was refused", "", err)
			return
		}
	}
	outcome, err := h.Service.saveCredentials(input)
	var refusal credentialRefusal
	switch {
	case errors.As(err, &refusal):
		respond(w, refusal.status, refusal)
	case err != nil:
		apiError(w, http.StatusInternalServerError, err.Error())
	default:
		respond(w, http.StatusOK, outcome)
	}
}

// saveCredentials stores one save's values, usually one row's, into its
// request's project scope through the store goblins auth store writes, closes
// the request once it asks for nothing more (stillAsked is empty), and then,
// after answering, refreshes the project's running goblins and tells the CEO
// the names.
func (s *Service) saveCredentials(input credentialSave) (credentialOutcome, error) {
	refuse := func(status int, message string) (credentialOutcome, error) {
		return credentialOutcome{}, credentialRefusal{status: status, Message: message}
	}
	s.credentialSaves.Lock()
	defer s.credentialSaves.Unlock()
	request, err := s.openCredential(input.ID, input.Generation)
	if err != nil {
		return credentialOutcome{}, err
	}
	if len(input.Values) == 0 {
		return refuse(http.StatusBadRequest, "Paste at least one value.")
	}
	var names, plain []string
	for name := range input.Values {
		switch {
		case slices.Contains(request.Plain, name) && slices.Contains(request.Received, name):
			return refuse(http.StatusConflict, name+" already reached the goblin. Ask for a new card to send it again.")
		case slices.Contains(request.Plain, name):
			plain = append(plain, name)
		case !slices.Contains(request.Names, name):
			return refuse(http.StatusBadRequest, "The save names something this request does not ask for. Refresh the board.")
		case slices.Contains(request.Saved, name):
			return refuse(http.StatusConflict, name+" is already stored by this request. Ask for a new one to store it again.")
		default:
			names = append(names, name)
		}
	}
	slices.Sort(names)
	slices.Sort(plain)
	if len(names) > 0 && s.Options.Credentials == nil {
		return refuse(http.StatusServiceUnavailable, "This board cannot store credentials. Use the terminal command on the card.")
	}
	// A plain value goes into the goblin's conversation, so one that holds
	// a key is refused without repeating it. A secret key is refused whatever
	// he says, and one the value and the name together prove public is sent. A
	// Google API key may be made for browsers, so that one is his to say. Each
	// side of an equals sign is read, since a line of an env file holds its
	// value there.
	for _, name := range plain {
		value := input.Values[name]
		switch {
		case strings.TrimSpace(value) == "":
			return refuse(http.StatusBadRequest, name+" is empty.")
		case len(value) > maxCredentialValue:
			return refuse(http.StatusBadRequest, fmt.Sprintf("%s is longer than %d KiB.", name, maxCredentialValue>>10))
		case strings.ContainsFunc(value, unicode.IsControl):
			return refuse(http.StatusBadRequest, name+" holds a line break or a tab. Type it as one line. Nothing was sent.")
		case auth.HoldsSecretKey(value):
			return refuse(http.StatusBadRequest, name+" holds a secret key, and this field sends its value to the goblin as plain text. Nothing was sent. A secret goes only in a hidden field.")
		case slices.Contains(auth.ExposedKeys(value), auth.GoogleAPIKey) && !slices.Contains(input.NotSecret, name):
			return credentialOutcome{}, credentialRefusal{status: http.StatusBadRequest, LooksLikeKey: true, Message: name + " holds a Google API key, and this field sends its value to the goblin as plain text. Nothing was sent. If it is a browser key, say so below. A server key belongs in a secret field."}
		case slices.ContainsFunc(strings.FieldsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || r == '=' }), func(part string) bool {
			return auth.SecretShape(part) != ""
		}) && !slices.Contains(input.NotSecret, name) && !auth.PlainIdentifier(name, strings.TrimSpace(value)) && !auth.PlainPublicKey(name, strings.TrimSpace(value)):
			return credentialOutcome{}, credentialRefusal{status: http.StatusBadRequest, LooksLikeKey: true, Message: name + " looks like a key, and this field sends its value to the goblin as plain text. Nothing was sent. If it is meant to be public, say so below. A secret goes only in a hidden field."}
		}
	}
	for _, name := range names {
		value := input.Values[name]
		switch {
		case strings.TrimSpace(value) == "":
			return refuse(http.StatusBadRequest, name+" is empty.")
		case len(value) > maxCredentialValue:
			return refuse(http.StatusBadRequest, fmt.Sprintf("%s is longer than %d KiB.", name, maxCredentialValue>>10))
		case strings.ContainsAny(value, "\r\n\t"):
			return refuse(http.StatusBadRequest, name+" holds a line break or a tab. Paste it as one line. Nothing was stored.")
		case auth.ValueProblem(name, value) != "":
			return refuse(http.StatusBadRequest, auth.ValueProblem(name, value)+". Nothing was stored.")
		}
	}
	// A save of plain values alone opens no store, and the names the scope
	// held when the board last looked stand for what it holds.
	existing := request.Existing
	var saved, replaced []string
	var failure error
	if len(names) > 0 || len(input.Replace) > 0 {
		var store auth.Store
		if store, existing, err = s.confirmReplacing(request, names, input.Replace); err != nil {
			return credentialOutcome{}, err
		}
		// The goblin's notice reads what the card still asks for from the
		// listing just taken, not the one the board last kept.
		request.Existing = existing
		for _, name := range names {
			if err := store.Set(auth.Key{Project: request.Project, Name: name}, input.Values[name]); err != nil {
				failure = fmt.Errorf("%s could not be stored: %s", name, bounded(err.Error(), 300))
				break
			}
			saved = append(saved, name)
			if slices.Contains(existing, name) {
				replaced = append(replaced, name)
			}
		}
		if len(saved) == 0 {
			return credentialOutcome{}, failure
		}
	}
	var written []string
	var unwritten string
	if request.EnvFile != "" {
		written, unwritten = writeEnvFile(request, input.Values, saved)
	}
	grantReason := ""
	if !input.isFetched {
		grantReason = s.grantSavedCredentials(request, saved)
	}
	now := time.Now().UTC()
	updated, err := s.Store.updateCredential(request.ID, func(r *CredentialRequest) {
		for _, name := range saved {
			if !slices.Contains(r.Saved, name) {
				r.Saved = append(r.Saved, name)
			}
		}
		for _, name := range replaced {
			if !slices.Contains(r.Replaced, name) {
				r.Replaced = append(r.Replaced, name)
			}
		}
		for _, name := range written {
			if !slices.Contains(r.Written, name) {
				r.Written = append(r.Written, name)
			}
		}
		if input.isFetched {
			for _, name := range saved {
				if !slices.Contains(r.Fetched, name) {
					r.Fetched = append(r.Fetched, name)
				}
			}
		}
		var reasons []string
		if failure != nil {
			reasons = append(reasons, failure.Error())
		}
		if unwritten != "" {
			reasons = append(reasons, unwritten)
		}
		if grantReason != "" {
			reasons = append(reasons, grantReason)
		}
		if len(reasons) > 0 {
			r.Reason = strings.Join(reasons, "; ")
		}
		for _, name := range plain {
			if r.Values == nil {
				r.Values = map[string]string{}
			}
			r.Values[name] = input.Values[name]
			r.Received = append(r.Received, name)
		}
		// It closes only once every secret is saved or was stored after the
		// card was filed, and every plain value has arrived: a secret the scope
		// held at filing is one the asker wants replaced, so it keeps the card
		// open until its new value is saved.
		if len(stillAsked(*r)) == 0 {
			r.State, r.ClosedAt = "saved", &now
		}
	})
	if err != nil {
		return credentialOutcome{}, fmt.Errorf("stored %s, but the board could not record it: %w", strings.Join(slices.Concat(saved, plain), ", "), err)
	}
	if updated.State == "saved" {
		if err := s.Store.closeWaitsForCard(updated, "overlord"); err != nil {
			s.publish(err)
		}
	}
	s.credentialWork.Add(1)
	go s.afterCredentialSave(updated, saved, plain)
	s.notify()
	if failure != nil {
		return credentialOutcome{}, fmt.Errorf("stored %s, then %w; the CEO is told", strings.Join(saved, ", "), failure)
	}
	return credentialOutcome{ID: updated.ID, State: updated.State, Saved: saved, Replaced: replaced, Received: plain}, nil
}

// openCredential finds the open request a card names, under its current
// generation and within its lifetime, with no terminal open for it.
func (s *Service) openCredential(id, generation string) (CredentialRequest, error) {
	request, found := s.Store.credential(id)
	switch {
	case !found || generation == "" || generation != request.Generation:
		return request, credentialRefusal{status: http.StatusConflict, Message: "This credential request is not on the board. Refresh the board."}
	case request.State != "open":
		return request, credentialRefusal{status: http.StatusConflict, Message: "This credential request was already " + request.State + ". Ask for a new one to store again."}
	case !time.Now().Before(request.ExpiresAt):
		return request, credentialRefusal{status: http.StatusConflict, Message: "This credential request expired. Ask for a new one."}
	case credentialTerminalOpen(s.Store.Snapshot().Runs, request.ID):
		return request, credentialRefusal{status: http.StatusConflict, Message: "A terminal for this request is open. Finish it there first."}
	}
	return request, nil
}

// credentialTerminalOpen reports whether a terminal for the request is ready
// or running: until it ends, neither a save, another terminal nor expiry acts
// on the request.
func credentialTerminalOpen(runs []Run, id string) bool {
	return slices.ContainsFunc(runs, func(r Run) bool {
		return r.CredentialRequest == id && (r.State == "ready" || r.State == "running")
	})
}

// confirmReplacing refuses to store names the scope already holds unless
// replace confirms each, naming the ones to confirm. It returns the store and
// the names the scope holds.
func (s *Service) confirmReplacing(request CredentialRequest, names, replace []string) (auth.Store, []string, error) {
	for _, name := range replace {
		if !slices.Contains(names, name) {
			return nil, nil, credentialRefusal{status: http.StatusBadRequest, Message: "Confirm replacing only names you are storing."}
		}
	}
	store, existing, err := s.heldNames(request)
	if err != nil {
		return nil, nil, err
	}
	var unconfirmed []string
	for _, name := range names {
		if slices.Contains(existing, name) && !slices.Contains(replace, name) {
			unconfirmed = append(unconfirmed, name)
		}
	}
	if len(unconfirmed) > 0 {
		return nil, nil, unconfirmedReplacing(request, unconfirmed)
	}
	return store, existing, nil
}

// unconfirmedReplacing refuses storing names the scope already holds, naming
// them for the card to ask about.
func unconfirmedReplacing(request CredentialRequest, names []string) credentialRefusal {
	return credentialRefusal{status: http.StatusConflict, Message: strings.Join(names, ", ") + " already holds a value for " + request.Project + ". Confirm replacing it.", Existing: names}
}

// heldNames reads which of a request's names its scope holds from the
// store's listing, records them on the request for its card, and returns the
// store and those names. A listing that leaves the card asking for nothing,
// each name saved or stored after filing, closes it as saved, as a save
// would, and refuses the action that looked.
func (s *Service) heldNames(request CredentialRequest) (auth.Store, []string, error) {
	store, err := s.Options.Credentials()
	if err != nil {
		return nil, nil, credentialRefusal{status: http.StatusServiceUnavailable, Message: "The credential store cannot be opened: " + bounded(err.Error(), 300)}
	}
	existing, err := storedNames(store, request.Project, request.Names)
	if err != nil {
		return nil, nil, credentialRefusal{status: http.StatusServiceUnavailable, Message: "The credential store cannot be listed: " + bounded(err.Error(), 300)}
	}
	if !slices.Equal(existing, request.Existing) {
		now := time.Now().UTC()
		updated, err := s.Store.updateCredential(request.ID, func(r *CredentialRequest) {
			r.Existing = existing
			if r.State == "open" && len(stillAsked(*r)) == 0 {
				r.State, r.ClosedAt = "saved", &now
			}
		})
		if err != nil {
			return nil, nil, err
		}
		s.notify()
		if updated.State == "saved" {
			if err := s.Store.closeWaitsForCard(updated, "overlord"); err != nil {
				s.publish(err)
			}
			outside := slices.DeleteFunc(slices.Clone(updated.Names), func(name string) bool { return slices.Contains(updated.Saved, name) })
			notice := strings.Join(outside, ", ") + " stored for " + updated.Project + " outside its card (" + updated.ID + "), so the card asks for nothing more and closed as saved"
			if updated.Task != "" {
				var services []string
				for _, name := range outside {
					for _, service := range updated.Services[name] {
						if !slices.Contains(services, service) {
							services = append(services, service)
						}
					}
				}
				if len(services) == 0 {
					services = []string{"<service>"}
				}
				notice += "; the keys stored outside it granted " + updated.Task + " no service: if it needs them, grant them with goblins auth grant " + updated.Task + " " + strings.Join(services, " ")
			}
			s.credentialNotice(updated, notice)
			return nil, nil, credentialRefusal{status: http.StatusConflict, Message: "Every key this card asks for is stored now, so it closed."}
		}
	}
	return store, existing, nil
}

// credentialTerminalInput is what a card's Run posts: the request and the
// names it confirmed replacing. It names no value: each one is typed in the
// terminal it opens.
type credentialTerminalInput struct {
	ID         string   `json:"id"`
	Generation string   `json:"generation"`
	Replace    []string `json:"replace"`
}

// openCredentialTerminal opens a terminal on the request's card that stores
// the values a request still needs with goblins auth store, which reads each one
// without showing it, so no value is kept on the board. It takes the save's
// checks, from this machine only, and its terminal shows only on the board's
// own page on this PC.
func (h *HTTP) openCredentialTerminal(w http.ResponseWriter, r *http.Request) {
	if problem := loopbackProblem(r, h.Host); problem != "" {
		apiError(w, http.StatusForbidden, problem)
		return
	}
	var input credentialTerminalInput
	if err := decodeBody(w, r, &input, 4096); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if card, found := h.Service.Store.credential(input.ID); found && card.TaskGeneration != "" {
		if _, err := h.Service.overlordsBoard(r, h.Host, time.Now(), grantingBoard); err != nil {
			h.refuse(w, http.StatusForbidden, "credentials", "A task credential terminal on a board was refused", "", err)
			return
		}
	}
	run, err := h.Service.credentialTerminal(input)
	var refusal credentialRefusal
	switch {
	case errors.As(err, &refusal):
		respond(w, refusal.status, refusal)
	case err != nil:
		apiError(w, http.StatusInternalServerError, err.Error())
	default:
		respond(w, http.StatusOK, struct {
			RunID string `json:"run_id"`
		}{run.ID})
	}
}

// credentialTerminal makes the run item that opens a request's terminal, for
// every name it does not have yet that the scope does not hold, and each held
// one replace confirms, and queues it to run at once.
func (s *Service) credentialTerminal(input credentialTerminalInput) (Run, error) {
	if s.Options.Credentials == nil || s.Options.Runs == nil {
		return Run{}, credentialRefusal{status: http.StatusServiceUnavailable, Message: "This board cannot open a terminal. Copy the command instead."}
	}
	s.credentialSaves.Lock()
	defer s.credentialSaves.Unlock()
	request, err := s.openCredential(input.ID, input.Generation)
	if err != nil {
		return Run{}, err
	}
	_, existing, err := s.heldNames(request)
	if err != nil {
		return Run{}, err
	}
	for _, name := range input.Replace {
		if !slices.Contains(existing, name) || slices.Contains(request.Saved, name) {
			return Run{}, credentialRefusal{status: http.StatusBadRequest, Message: "Confirm replacing only stored names this request still needs."}
		}
	}
	var names, unconfirmed []string
	for _, name := range request.Names {
		switch {
		case slices.Contains(request.Saved, name):
		case slices.Contains(existing, name) && !slices.Contains(input.Replace, name):
			unconfirmed = append(unconfirmed, name)
		default:
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return Run{}, unconfirmedReplacing(request, unconfirmed)
	}
	executable, err := os.Executable()
	if err != nil {
		return Run{}, err
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	command := "$ErrorActionPreference = 'Stop'\n$env:GOBLINS_HOME = " + quote(s.Store.Home.Root) + "\n$env:GOBLINS_STATE_OVERRIDE = " + quote(s.Store.Home.State) + "\n" +
		"Write-Host " + quote("Type or paste each value for "+request.Project+", then press Enter. Nothing you type is shown.") + "\n"
	// goblins auth store refuses a value of the wrong shape with exit code 2,
	// saying why, and the terminal asks for it again, three times at most.
	for _, name := range names {
		command += "$tries = 0\ndo { $tries++; & " + quote(executable) + " auth store --project " + quote(request.Project) + " " + quote(name) + "; $code = $LASTEXITCODE } while ($code -eq 2 -and $tries -lt " + fmt.Sprint(credentialTerminalTries) + ")\nif ($code -ne 0) { exit $code }\n"
	}
	command += "exit 0\n"
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Run{}, err
	}
	identity := sha256.Sum256([]byte(s.Instance + "\n" + request.ID + "\n" + request.Generation))
	now := time.Now().UTC()
	run, err := s.recordBoardRun(Run{ID: "credential-" + hex.EncodeToString(nonce[:]), Identity: hex.EncodeToString(identity[:]), Title: "Type " + strings.Join(names, ", ") + " for " + request.Project + " in a terminal on this PC", Shell: "powershell", Command: command, Cwd: s.Store.Home.Root, State: "ready", CreatedAt: now, ExpiresAt: now.Add(runLifetime), CredentialRequest: request.ID, CredentialNames: names})
	if err != nil {
		return Run{}, err
	}
	if _, err := s.Store.Queue(Action{ID: "run-" + run.ID, Kind: "run", RunID: run.ID, Generation: run.Identity}); err != nil {
		return Run{}, err
	}
	return run, nil
}

// credentialTerminalEnded checks the rows a request's terminal stored: each
// name it ran for that the scope holds now and did not hold before, and,
// when the terminal finished cleanly, every name it ran for that the scope
// holds. The request closes once every name is saved, one held at filing that
// it skipped included, and the CEO hears the names; goblins auth store refreshed the
// project's goblins itself. The caller holds credentialSaves.
func (s *Service) credentialTerminalEnded(r Run, code *int) {
	request, found := s.Store.credential(r.CredentialRequest)
	if !found || request.State != "open" || s.Options.Credentials == nil {
		return
	}
	var stored []string
	var listErr error
	store, storeErr := s.Options.Credentials()
	if storeErr == nil {
		stored, listErr = storedNames(store, request.Project, request.Names)
	}
	finished := code != nil && *code == 0
	var typed []string
	for _, name := range r.CredentialNames {
		if slices.Contains(stored, name) && (finished || !slices.Contains(request.Existing, name)) {
			typed = append(typed, name)
		}
	}
	if len(typed) == 0 {
		s.credentialNotice(request, "the terminal for "+strings.Join(r.CredentialNames, ", ")+" in "+request.Project+" ended with nothing stored ("+request.ID+"); the card still asks for them")
		return
	}
	// The listing just taken is what the scope holds now: the card's close and
	// the goblin's notice read what is still asked from it.
	isListed := storeErr == nil && listErr == nil
	if isListed {
		request.Existing = stored
	}
	// The terminal stored its values in the scope; those for an env file
	// are read back from there.
	var written []string
	var unwritten string
	if request.EnvFile != "" {
		values := map[string]string{}
		for _, name := range typed {
			if value, ok, err := store.Get(auth.Key{Project: request.Project, Name: name}); err == nil && ok {
				values[name] = value
			}
		}
		written, unwritten = writeEnvFile(request, values, typed)
	}
	grantReason := s.grantSavedCredentials(request, typed)
	now := time.Now().UTC()
	updated, err := s.Store.updateCredential(request.ID, func(c *CredentialRequest) {
		for _, name := range typed {
			if !slices.Contains(c.Saved, name) {
				c.Saved = append(c.Saved, name)
			}
			if !slices.Contains(c.Typed, name) {
				c.Typed = append(c.Typed, name)
			}
			if slices.Contains(c.Existing, name) && !slices.Contains(c.Replaced, name) {
				c.Replaced = append(c.Replaced, name)
			}
		}
		for _, name := range written {
			if !slices.Contains(c.Written, name) {
				c.Written = append(c.Written, name)
			}
		}
		if unwritten != "" {
			c.Reason = unwritten
		}
		if grantReason != "" {
			c.Reason = strings.TrimSpace(c.Reason + " " + grantReason)
		}
		if isListed {
			c.Existing = slices.Clone(stored)
		}
		if len(stillAsked(*c)) == 0 {
			c.State, c.ClosedAt = "saved", &now
		}
	})
	if err != nil {
		s.publish(err)
		return
	}
	if updated.State == "saved" {
		if err := s.Store.closeWaitsForCard(updated, "overlord"); err != nil {
			s.publish(err)
		}
	}
	detail := strings.Join(typed, ", ") + " stored for " + request.Project + " in a terminal on this PC (" + request.ID + "); goblins auth store refreshed the project's running goblins itself"
	if len(written) > 0 {
		detail += "; " + strings.Join(written, ", ") + " written to " + request.EnvFile
	}
	if unwritten != "" {
		detail += "; " + unwritten
	}
	if grantReason != "" {
		detail += "; " + grantReason
	}
	if updated.State == "open" {
		detail += "; the card still asks for " + strings.Join(stillAsked(updated), ", ")
	}
	s.credentialNotice(updated, detail)
	s.notify()
}

// stillAsked are the inputs an open card still asks for: its secrets not
// saved, unless the scope holds one it did not hold when the card was filed,
// and its plain values not received.
func stillAsked(request CredentialRequest) []string {
	return slices.DeleteFunc(request.inputs(), func(name string) bool {
		storedAfterFiling := slices.Contains(request.Existing, name) && !slices.Contains(request.Held, name)
		return slices.Contains(request.Saved, name) || slices.Contains(request.Received, name) || storedAfterFiling
	})
}

// afterCredentialSave runs the refresh goblins auth store runs after it writes,
// so the project's running goblins re-source their auth.ps1, and tells the
// CEO which names the save stored for which project, which plain values
// reached the goblin's card, and who was told. A save of plain values alone
// refreshes nothing.
func (s *Service) afterCredentialSave(request CredentialRequest, saved, received []string) {
	defer s.credentialWork.Done()
	var told []string
	var refreshErr error
	if s.Options.RefreshCredentials != nil && len(saved) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), credentialRefreshTimeout)
		told, refreshErr = s.Options.RefreshCredentials(ctx, request.Project)
		cancel()
		if _, err := s.Store.updateCredential(request.ID, func(r *CredentialRequest) { r.Told = told }); err != nil {
			s.publish(err)
		}
	}
	var parts []string
	switch {
	case len(saved) == 0:
	case !slices.ContainsFunc(saved, func(name string) bool { return !slices.Contains(request.Fetched, name) }):
		parts = append(parts, strings.Join(saved, ", ")+" fetched from the key page into "+request.Project+"'s vault")
	default:
		parts = append(parts, strings.Join(saved, ", ")+" stored for "+request.Project+" from the board")
	}
	if len(received) > 0 {
		parts = append(parts, strings.Join(received, ", ")+" entered on the card for "+cmp.Or(request.Task, "the CEO"))
	}
	detail := strings.Join(parts, " and ") + " (" + request.ID + ")"
	switch {
	case len(told) > 0:
		detail += "; told " + strings.Join(told, ", ") + " to re-source auth.ps1"
	case s.Options.RefreshCredentials != nil && len(saved) > 0:
		detail += "; no running " + request.Project + " goblin to tell"
	}
	if written := slices.DeleteFunc(slices.Clone(saved), func(name string) bool { return !slices.Contains(request.Written, name) }); len(written) > 0 {
		detail += "; " + strings.Join(written, ", ") + " written to " + request.EnvFile
	}
	if request.Reason != "" {
		detail += "; " + request.Reason
	}
	if request.State == "open" {
		detail += "; the card still asks for " + strings.Join(stillAsked(request), ", ")
	}
	if refreshErr != nil {
		detail += "; the refresh reported: " + bounded(refreshErr.Error(), 500)
	}
	s.credentialNotice(request, detail)
	s.notify()
}

// credentialNotice puts a notice about a request in the CEO's wake queue,
// asking it nothing.
func (s *Service) credentialNotice(request CredentialRequest, detail string) {
	key := request.Task
	if key == "" {
		key = "credentials"
	}
	if _, err := wake.Append(s.Store.Home.State, "review", key, bounded(detail, 4000)); err != nil {
		s.publish(err)
	} else if _, err := wake.PublishEpisode(s.Store.Home.State); err != nil {
		s.publish(err)
	}
}

// expireCredentials closes each request nobody saved within its lifetime and
// tells the CEO the names still unsaved, so it can ask again if they are still
// needed. A request whose terminal is open expires once the terminal ends.
func (s *Service) expireCredentials(now time.Time) error {
	s.credentialSaves.Lock()
	defer s.credentialSaves.Unlock()
	expired, err := s.Store.expireCredentials(now)
	for _, request := range expired {
		if unsaved := stillAsked(request); len(unsaved) > 0 {
			s.credentialNotice(request, strings.Join(unsaved, ", ")+" for "+request.Project+": the credential request "+request.ID+" expired unsaved after 24 hours; file it again if the values are still needed")
		} else {
			s.credentialNotice(request, "the card "+request.ID+" for "+request.Project+" ("+request.Why+") expired after 24 hours with nobody pressing Done; file it again if the step is still needed")
		}
	}
	return err
}

func (s *Store) expireCredentials(now time.Time) ([]CredentialRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []CredentialRequest
	for i := range s.db.Credentials {
		if r := &s.db.Credentials[i]; r.State == "open" && !now.Before(r.ExpiresAt) && !credentialTerminalOpen(s.db.Runs, r.ID) {
			closed := now.UTC()
			r.State, r.Reason, r.ClosedAt = "expired", "Nobody saved it within 24 hours.", &closed
			expired = append(expired, r.clone())
		}
	}
	if len(expired) == 0 {
		return nil, nil
	}
	return expired, s.save()
}

// pruneCredentials drops requests closed for longer than their retention.
func (s *Store) pruneCredentials(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := slices.DeleteFunc(slices.Clone(s.db.Credentials), func(r CredentialRequest) bool {
		return r.State != "open" && r.ClosedAt != nil && now.Sub(*r.ClosedAt) >= closedCredentialRetention
	})
	if len(kept) == len(s.db.Credentials) {
		return nil
	}
	s.db.Credentials = kept
	return s.save()
}
