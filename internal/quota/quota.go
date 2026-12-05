// Package quota interprets what quota-axi knows about this machine's
// provider subscriptions, so a spawn can tell whether the lane it wants has
// headroom before dispatching a goblin into a wall.
package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/axi"
	"github.com/fpresta0607/code-goblins/internal/execx"
)

// MaxAge is how old a snapshot may be before it is no evidence at all.
const MaxAge = time.Hour

// Report is the interpreted snapshot: every provider quota-axi measured.
type Report struct {
	GeneratedAt time.Time
	Providers   map[string]Provider
}

// Provider is one subscription's headroom by scope.
type Provider struct {
	Name        string
	Plan        string
	Source      string
	Status      string
	RefreshedAt time.Time
	// Stale is quota-axi's own verdict that its numbers are old.
	Stale bool
	// Known is whether quota-axi understands this provider's quota semantics
	// at all; cursor and copilot report windows it cannot interpret.
	Known bool
	// Scopes are the effective availabilities: "all_models" plus any
	// model-scoped window such as "model:fable".
	Scopes map[string]Scope
	// Resets maps a window id to when it resets, for naming a wall's end.
	Resets map[string]time.Time
	// Windows are the provider's windows with what each has used, and Credits
	// its credit balance when it reports one.
	Windows []Window
	Credits *Credits
}

// Window is one of a provider's allowance windows and how much of it is used.
type Window struct {
	ID            string
	Label         string
	Kind          string
	WindowSeconds float64
	PercentUsed   float64
	ResetsAt      time.Time
}

// Credits is a provider's credit balance.
type Credits struct {
	Remaining float64
	Unlimited bool
	Unit      string
}

// Scope is the effective headroom for one scope of a provider.
type Scope struct {
	Name      string
	BoundedBy []string
	// Known is whether the percentage is measured; an unknown percentage
	// never reads as zero.
	Known            bool
	PercentRemaining float64
	// Runway is quota-axi's verdict: through_reset, projected_exhaustion,
	// exhausted_now, or unknown.
	Runway               string
	UsableRunwaySeconds  int
	ProjectedExhaustedAt time.Time
	// ResetsAt is when the limiting window resets; zero when unknown.
	ResetsAt time.Time
}

// Headroom is what the report says about one harness and model.
type Headroom struct {
	Provider string
	Scope    string
	// Known is false when there is no evidence for this harness or model:
	// the provider is absent, stale, or not understood. No evidence never
	// blocks a spawn.
	Known bool
	// Exhausted is the one finding that makes a lane unusable: quota-axi
	// says exhausted_now, or a measured zero percent remaining.
	Exhausted            bool
	PercentRemaining     int
	Runway               string
	ResetsAt             time.Time
	ProjectedExhaustedAt time.Time
}

// Headroom reads the evidence for a harness and model. The harness name is
// the provider name for every harness quota-axi measures (claude and codex);
// a model-scoped window is preferred when quota-axi reports one for the
// model, otherwise the all-models scope bounds it.
func (r Report) Headroom(harness, model string) Headroom {
	h := Headroom{Provider: harness}
	p, ok := r.Providers[harness]
	if !ok || p.Stale || !p.Known {
		return h
	}
	scope, ok := p.Scopes["model:"+model]
	if !ok || model == "" {
		scope, ok = p.Scopes["all_models"]
	}
	if !ok {
		return h
	}
	h.Scope = scope.Name
	h.Known = true
	h.PercentRemaining = int(scope.PercentRemaining)
	h.Runway = scope.Runway
	h.ResetsAt = scope.ResetsAt
	h.ProjectedExhaustedAt = scope.ProjectedExhaustedAt
	h.Exhausted = scope.Runway == "exhausted_now" || (scope.Known && scope.PercentRemaining <= 0)
	return h
}

// String is the one-line finding a spawn prints beside the lane it applies to.
func (h Headroom) String() string {
	if !h.Known {
		return h.Provider + ": no quota evidence"
	}
	if h.Exhausted {
		reset := "reset time unknown"
		if !h.ResetsAt.IsZero() {
			reset = "resets " + h.ResetsAt.UTC().Format(time.RFC3339)
		}
		return fmt.Sprintf("%s %s exhausted_now, %s", h.Provider, h.Scope, reset)
	}
	line := fmt.Sprintf("%s %s %d%% remaining, runway %s", h.Provider, h.Scope, h.PercentRemaining, h.Runway)
	if h.Runway == "projected_exhaustion" && !h.ProjectedExhaustedAt.IsZero() {
		line += ", projected exhausted " + h.ProjectedExhaustedAt.UTC().Format(time.RFC3339)
	}
	return line
}

// Reader runs quota-axi and interprets its answer.
type Reader struct {
	Commands execx.Runner
	// Now is the clock the snapshot's age is judged against; nil means the
	// wall clock.
	Now func() time.Time
	// Accounts are the Claude accounts read apart from the sign-in the
	// environment names, each into its own Allowance; nil, or accounts that
	// cannot be read, reads none.
	Accounts func() ([]Account, error)
}

// Account is a Claude account read apart from the sign-in the environment
// names: its name, the Claude Code folder it is signed in to, and the folder
// quota-axi keeps its cache of it in, which no other reading shares, since
// quota-axi keeps one cache for each provider and would mix two accounts'.
// IsDefault says its folder is the one the environment names, so its reading
// is that sign-in's and no second read is made.
type Account struct {
	Name      string
	Folder    string
	Cache     string
	IsDefault bool
}

// Allowance is the name the allowance a goblin on harness and account draws
// from goes by in a Report's Providers: the harness's own, or the harness, a
// colon and the account for one on a Claude account the home names (#3032).
func Allowance(harness, account string) string {
	if account == "" {
		return harness
	}
	return harness + ":" + account
}

// Read returns the report, or the one-line reason the check was skipped. A
// missing, failing, unparseable, or stale quota-axi is no evidence and never
// a block: the caller routes as configured and says the check was skipped.
func (r Reader) Read(ctx context.Context) (Report, string) {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	var report Report
	payload, err := axi.Quota{Commands: r.Commands}.JSON(ctx)
	if err == nil {
		report, err = Parse(payload, now())
	}
	if err != nil {
		return report, strings.Join(strings.Fields(err.Error()), " ")
	}
	// Accounts that cannot be read, which their own readers report, are none,
	// and the plain reading stands.
	if r.Accounts != nil {
		if accounts, err := r.Accounts(); err == nil {
			r.readAccounts(ctx, report, accounts, now())
		}
	}
	return report, ""
}

// readAccounts adds each account's Claude reading to report under its
// Allowance, all read at once. One whose read fails or is stale is left out,
// which is no evidence, as for any provider.
func (r Reader) readAccounts(ctx context.Context, report Report, accounts []Account, now time.Time) {
	readings := make([]Provider, len(accounts))
	isRead := make([]bool, len(accounts))
	var reads sync.WaitGroup
	for i, account := range accounts {
		if account.IsDefault {
			readings[i], isRead[i] = report.Providers["claude"]
			continue
		}
		reads.Go(func() {
			payload, err := axi.Quota{Commands: r.Commands}.ClaudeAccount(ctx, account.Folder, account.Cache)
			if err != nil {
				return
			}
			if reading, err := Parse(payload, now); err == nil {
				readings[i], isRead[i] = reading.Providers["claude"]
			}
		})
	}
	reads.Wait()
	for i, account := range accounts {
		if isRead[i] {
			report.Providers[Allowance("claude", account.Name)] = readings[i]
		}
	}
}

// payload is the part of quota-axi's JSON (schemaVersion 3) a spawn reads.
// Numbers arrive as json.RawMessage because quota-axi prints "unknown" where
// it has no measurement, and an unknown must not fail the whole snapshot.
type payload struct {
	GeneratedAt string `json:"generatedAt"`
	Providers   []struct {
		Provider string `json:"provider"`
		Plan     string `json:"plan"`
		Source   string `json:"source"`
		Windows  []struct {
			ID            string          `json:"id"`
			Label         string          `json:"label"`
			Kind          string          `json:"kind"`
			WindowSeconds json.RawMessage `json:"windowSeconds"`
			PercentUsed   json.RawMessage `json:"percentUsed"`
			ResetsAt      string          `json:"resetsAt"`
		} `json:"windows"`
		Credits *struct {
			Remaining json.RawMessage `json:"remaining"`
			Unlimited bool            `json:"unlimited"`
			Unit      string          `json:"unit"`
		} `json:"credits"`
		State struct {
			Stale       bool             `json:"stale"`
			Status      string           `json:"status"`
			RefreshedAt refreshTimestamp `json:"refreshedAt"`
		} `json:"state"`
		QuotaSemantics struct {
			Status                string `json:"status"`
			EffectiveAvailability []struct {
				Scope                     string          `json:"scope"`
				BoundedBy                 []string        `json:"boundedBy"`
				Status                    string          `json:"status"`
				EffectivePercentRemaining json.RawMessage `json:"effectivePercentRemaining"`
				Runway                    struct {
					Status               string          `json:"status"`
					UsableRunwaySeconds  json.RawMessage `json:"usableRunwaySeconds"`
					LimitingWindowID     string          `json:"limitingWindowId"`
					ProjectedExhaustedAt string          `json:"projectedExhaustedAt"`
				} `json:"runway"`
			} `json:"effectiveAvailability"`
		} `json:"quotaSemantics"`
	} `json:"providers"`
}

type refreshTimestamp struct {
	value     string
	isPresent bool
}

func (timestamp *refreshTimestamp) UnmarshalJSON(data []byte) error {
	*timestamp = refreshTimestamp{isPresent: true}
	return json.Unmarshal(data, &timestamp.value)
}

// Parse interprets quota-axi --json. It fails on unparseable input, on a
// snapshot with no generation time, and on one older than MaxAge, so all
// three read as "no evidence" to the caller.
func Parse(data []byte, now time.Time) (Report, error) {
	var in payload
	if err := json.Unmarshal(data, &in); err != nil {
		return Report{}, fmt.Errorf("quota-axi: unparseable snapshot: %w", err)
	}
	generated, err := time.Parse(time.RFC3339Nano, in.GeneratedAt)
	if err != nil {
		return Report{}, errors.New("quota-axi: snapshot has no generation time")
	}
	isStale := now.Sub(generated) > MaxAge
	report := Report{GeneratedAt: generated, Providers: map[string]Provider{}}
	for _, p := range in.Providers {
		refreshed := generated
		if p.State.RefreshedAt.isPresent {
			refreshed, _ = time.Parse(time.RFC3339Nano, p.State.RefreshedAt.value)
		}
		provider := Provider{Name: p.Provider, Plan: p.Plan, Source: p.Source, Status: p.State.Status, RefreshedAt: refreshed, Stale: p.State.Stale || isStale, Known: p.QuotaSemantics.Status == "known", Scopes: map[string]Scope{}, Resets: map[string]time.Time{}}
		for _, w := range p.Windows {
			at, err := time.Parse(time.RFC3339Nano, w.ResetsAt)
			if err == nil {
				provider.Resets[w.ID] = at
			}
			// A window whose use quota-axi could not measure is no reading.
			if used, ok := number(w.PercentUsed); ok {
				seconds, _ := number(w.WindowSeconds)
				provider.Windows = append(provider.Windows, Window{ID: w.ID, Label: w.Label, Kind: w.Kind, WindowSeconds: seconds, PercentUsed: used, ResetsAt: at.UTC()})
			}
		}
		if p.Credits != nil {
			if remaining, ok := number(p.Credits.Remaining); ok || p.Credits.Unlimited {
				provider.Credits = &Credits{Remaining: remaining, Unlimited: p.Credits.Unlimited, Unit: p.Credits.Unit}
			}
		}
		for _, e := range p.QuotaSemantics.EffectiveAvailability {
			scope := Scope{Name: e.Scope, BoundedBy: e.BoundedBy, Runway: e.Runway.Status, ResetsAt: provider.Resets[e.Runway.LimitingWindowID]}
			if percent, ok := number(e.EffectivePercentRemaining); ok && e.Status == "known" {
				scope.Known, scope.PercentRemaining = true, percent
			}
			if seconds, ok := number(e.Runway.UsableRunwaySeconds); ok {
				scope.UsableRunwaySeconds = int(seconds)
			}
			if at, err := time.Parse(time.RFC3339Nano, e.Runway.ProjectedExhaustedAt); err == nil {
				scope.ProjectedExhaustedAt = at
			}
			provider.Scopes[e.Scope] = scope
		}
		report.Providers[p.Provider] = provider
	}
	if isStale {
		return report, fmt.Errorf("quota-axi: snapshot is stale (generated %s)", generated.UTC().Format(time.RFC3339))
	}
	return report, nil
}

type WeeklyReading struct {
	Status           string    `json:"status"`
	PercentRemaining *float64  `json:"percent_remaining"`
	ResetsAt         time.Time `json:"resets_at"`
	ReadAt           time.Time `json:"read_at"`
	Source           string    `json:"source"`
}

func (r Report) Weekly(provider string, now time.Time) WeeklyReading {
	reading := WeeklyReading{Status: "unavailable"}
	harness, _, _ := strings.Cut(provider, ":")
	windowID := map[string]string{"claude": "seven_day", "codex": "weekly"}[harness]
	p, exists := r.Providers[provider]
	if !exists || windowID == "" {
		return reading
	}
	if p.Source == "oauth" || p.Source == "api" {
		reading.Source = p.Source
	}
	reading.ReadAt = p.RefreshedAt
	reading.ResetsAt = p.Resets[windowID]
	if p.Status == "auth_required" {
		reading.Status = "auth_required"
		return reading
	}
	if reading.ReadAt.IsZero() {
		return reading
	}
	if p.Stale || now.Sub(reading.ReadAt) > MaxAge || now.Sub(r.GeneratedAt) > MaxAge {
		reading.Status = "stale"
		return reading
	}
	if !p.Known || p.Status != "fresh" || p.Source != "oauth" || reading.ReadAt.After(now.Add(time.Minute)) || r.GeneratedAt.After(now.Add(time.Minute)) {
		return reading
	}
	for _, window := range p.Windows {
		if window.ID != windowID {
			continue
		}
		if math.IsNaN(window.PercentUsed) || math.IsInf(window.PercentUsed, 0) || window.PercentUsed < 0 || window.PercentUsed > 100 {
			return reading
		}
		remaining := 100 - window.PercentUsed
		reading.Status, reading.PercentRemaining = "available", &remaining
		return reading
	}
	return reading
}

// number reads a JSON number, and reports false for anything else (absent,
// null, or quota-axi's "unknown").
func number(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil {
		return 0, false
	}
	return value, true
}
