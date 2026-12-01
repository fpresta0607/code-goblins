package supervisor

import (
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// freshAccountsReport is accountsReport as quota-axi reads it fresh at now,
// with each week measured.
func freshAccountsReport(used map[string]float64, reset, now time.Time) quota.Report {
	report := accountsReport(used, reset)
	report.GeneratedAt = now
	for allowance, reading := range report.Providers {
		reading.Status, reading.Source, reading.RefreshedAt = "fresh", "oauth", now
		report.Providers[allowance] = reading
	}
	return report
}

// accountMoveWakes are the queued wakes that offer to move goblins to
// another Claude account.
func accountMoveWakes(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var offers []wake.Record
	for _, record := range records {
		if strings.HasPrefix(record.Detail, "account_floor:") {
			offers = append(offers, record)
		}
	}
	return offers
}

func TestTheFloorOffersOnceToMoveTheGoblinsItPausedToTheNextClaudeAccount(t *testing.T) {
	for _, test := range []struct {
		name      string
		used      map[string]float64
		wantOffer string
	}{
		{name: "account two has room", used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60}, wantOffer: "Move them to two until then?"},
		{name: "no account above its floor", used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 97}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			writeClaudeAccounts(t, h.Root, "one", "two")
			for _, id := range []string{"first", "second", "third"} {
				runningGoblinOn(t, h, id, "one")
			}
			now := time.Now().UTC().Truncate(time.Second)
			reset := now.Add(time.Hour)
			report := freshAccountsReport(test.used, reset, now)

			// Act, twice, as two fleet readings of one window and reset do
			allowancePass(t, handler.Service, &fleetWakes{}, report, now)
			awaitDispatch(t, handler.Service, spawner, 3)
			allowancePass(t, handler.Service, &fleetWakes{}, report, now.Add(time.Minute))

			// Assert
			offers := accountMoveWakes(t, h.State)
			if test.wantOffer == "" {
				if len(offers) != 0 {
					t.Fatalf("offers = %+v, want no move offered", offers)
				}
				return
			}
			want := "one's week is at its floor until " + reset.Format(time.RFC3339) + ". 3 goblins paused. " + test.wantOffer
			if len(offers) != 1 || !strings.Contains(offers[0].Detail, want) || !strings.Contains(offers[0].Detail, "goblins switch <id> --account two for each of first, second, third") {
				t.Fatalf("offers = %+v, want one asking %q for the three goblins", offers, want)
			}
		})
	}
}
