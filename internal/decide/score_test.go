package decide

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scoringStub answers each state with the reply its first word names, at a
// reported cost of a quarter dollar, which sums exactly.
func scoringStub(t *testing.T, replies map[string]string) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		raw, _ := io.ReadAll(request.Body)
		json.Unmarshal(raw, &body)
		state := body.Messages[1].Content
		reply := replies[strings.Fields(state)[0]]
		reply = strings.Replace(reply, `"cost":0.0002`, `"cost":0.25`, 1)
		io.WriteString(writer, reply)
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func scoring(server *httptest.Server, record string, budget float64) Scoring {
	return Scoring{
		Client:    Client{Settings: Settings{Model: "test/model", KeyEnv: "K", BaseURL: server.URL}, Key: func(string) (string, error) { return testKey, nil }},
		Question:  testQuestion,
		State:     lowerState,
		Record:    record,
		BudgetUSD: budget,
		WorstUSD:  0.25,
		Now:       func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) },
	}
}

func TestScoringStopsBeforeTheBudgetAndTheNextRunAsksOnlyWhatIsLeft(t *testing.T) {
	// Arrange
	server, calls := scoringStub(t, map[string]string{
		"one":   chatReply("debug", 0.9),
		"two":   chatReply("debug", 0.7),
		"three": chatReply("scout", 0.95),
	})
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	items := []Item{{ID: "a", Input: "ONE crash", Label: "debug"}, {ID: "b", Input: "TWO audit", Label: "scout"}, {ID: "c", Input: "THREE audit", Label: "scout"}}

	// Act
	first, firstErr := scoring(server, record, 0.6).Run(context.Background(), items)
	callsAfterFirst := *calls
	second, secondErr := scoring(server, record, 1).Run(context.Background(), items)

	// Assert
	if firstErr != nil || !first.IsStoppedAtLimit || first.Unasked != 1 || callsAfterFirst != 2 || first.SpentUSD != 0.5 {
		t.Errorf("first run = %+v, %v after %d calls; want two asked for $0.50 and one left before $0.60", first, firstErr, callsAfterFirst)
	}
	if secondErr != nil || second.IsStoppedAtLimit || *calls != 3 || second.SpentUSD != 0.75 {
		t.Errorf("second run = %+v, %v after %d calls; want only the third asked", second, secondErr, *calls)
	}
	if second.Answered != 3 || second.RightAnswered != 2 || second.Proposed != 3 || second.RightProposed != 2 {
		t.Errorf("second run = %+v, want three answered and two right", second)
	}
	wantBrier := (0.1*0.1 + 0.7*0.7 + 0.05*0.05) / 3
	if diff := second.Brier - wantBrier; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("Brier = %v, want %v", second.Brier, wantBrier)
	}
}

func TestScoringCountsAnAbstentionAsAProposalAndAFailureAsNeither(t *testing.T) {
	// Arrange
	server, _ := scoringStub(t, map[string]string{
		"low":    chatReply("debug", 0.5),
		"broken": chatReply("security", 0.9),
	})
	record := filepath.Join(t.TempDir(), "calls.jsonl")

	// Act
	report, err := scoring(server, record, 5).Run(context.Background(), []Item{{ID: "a", Input: "low", Label: "debug"}, {ID: "b", Input: "broken", Label: "debug"}})

	// Assert
	if err != nil || report.Answered != 0 || report.Abstained != 1 || report.Failed != 1 || report.Proposed != 1 || report.RightProposed != 1 {
		t.Errorf("report = %+v, %v; want one abstention that was right and one failure", report, err)
	}
}

func TestScoringAsksAFailedItemAgainAndSpendsWhatAnotherModelsRunCounted(t *testing.T) {
	// Arrange
	server, calls := scoringStub(t, map[string]string{"one": chatReply("debug", 0.9)})
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	item := Item{ID: "a", Input: "one", Label: "debug"}
	input := InputHash(testQuestion, "one")
	for _, earlier := range []Record{
		{Use: "kind", Input: input, Asked: "test/model", CountedUSD: 0.25, Answer: Answer{Outcome: Failed, Reason: "rate-limited"}},
		{Use: "kind", Input: input, Asked: "other/model", CountedUSD: 1, Answer: Answer{Outcome: Answered, Value: "scout", Proposed: "scout", Certainty: 1}},
	} {
		if err := Append(record, earlier); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	report, err := scoring(server, record, 2).Run(context.Background(), []Item{item})

	// Assert
	if err != nil || *calls != 1 || report.RightAnswered != 1 || report.SpentUSD != 1.5 {
		t.Errorf("report = %+v, %v after %d calls; want the item asked again of this model and $1.50 counted", report, err, *calls)
	}
}

func TestScoringAsksARewordedQuestionAgainButNotTheSameOne(t *testing.T) {
	// Arrange
	server, calls := scoringStub(t, map[string]string{"one": chatReply("debug", 0.9)})
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	items := []Item{{ID: "a", Input: "one", Label: "debug"}}
	if _, err := scoring(server, record, 5).Run(context.Background(), items); err != nil {
		t.Fatal(err)
	}
	same := scoring(server, record, 5)
	reworded := scoring(server, record, 5)
	reworded.Question.Options = []Option{{Value: "debug", Meaning: "find and fix a bug whose cause is unknown"}, testQuestion.Options[1]}

	// Act
	_, sameErr := same.Run(context.Background(), items)
	callsAfterSame := *calls
	_, rewordedErr := reworded.Run(context.Background(), items)

	// Assert
	if sameErr != nil || rewordedErr != nil || callsAfterSame != 1 || *calls != 2 {
		t.Errorf("calls = %d after the same question and %d after a reworded one (%v, %v); want 1 then 2", callsAfterSame, *calls, sameErr, rewordedErr)
	}
}

func TestScoringJudgesAReusedAnswerAgainstThisRunsFloor(t *testing.T) {
	// Arrange
	server, calls := scoringStub(t, map[string]string{"one": chatReply("debug", 0.7)})
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	items := []Item{{ID: "a", Input: "one", Label: "debug"}}
	first, firstErr := scoring(server, record, 1).Run(context.Background(), items)
	raised := scoring(server, record, 1)
	raised.Client.Settings.Floor = 0.8

	// Act
	second, secondErr := raised.Run(context.Background(), items)

	// Assert
	if firstErr != nil || first.Answered != 1 {
		t.Fatalf("first run = %+v, %v; want the answer at the default floor", first, firstErr)
	}
	if secondErr != nil || *calls != 1 || second.Answered != 0 || second.Abstained != 1 || second.RightProposed != 1 {
		t.Errorf("second run = %+v, %v after %d calls; want the recorded answer reused as an abstention under 0.80", second, secondErr, *calls)
	}
}

func TestScoringCountsTheWorstCaseForACallThatReportsNoCostAndNeverRecordsTheKeyOrTheText(t *testing.T) {
	// Arrange
	server := newStub(t, http.StatusTooManyRequests, `{}`)
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	run := scoring(server.server, record, 1)

	// Act
	report, err := run.Run(context.Background(), []Item{{ID: "a", Input: "Private brief text", Label: "debug"}})
	data, readErr := os.ReadFile(record)

	// Assert
	if err != nil || report.Failed != 1 || report.SpentUSD != 0.25 {
		t.Errorf("report = %+v, %v; want one failure counted at its worst case", report, err)
	}
	if readErr != nil || strings.Contains(string(data), testKey) || strings.Contains(strings.ToLower(string(data)), "private brief text") || !strings.Contains(string(data), `"input_sha256":"`+InputHash(testQuestion, "private brief text")+`"`) {
		t.Errorf("record = %s, %v; want the input's hash and neither the key nor the text", data, readErr)
	}
}

func TestScoringCountsNothingForAnItemItHadNoKeyToAsk(t *testing.T) {
	// Arrange
	server := newStub(t, http.StatusOK, chatReply("debug", 0.9))
	record := filepath.Join(t.TempDir(), "calls.jsonl")
	run := scoring(server.server, record, 1)
	run.Client.Key = func(string) (string, error) { return "", nil }

	// Act
	report, err := run.Run(context.Background(), []Item{{ID: "a", Input: "one", Label: "debug"}})
	records, readErr := ReadRecords(record)

	// Assert
	if err != nil || report.Failed != 1 || report.SpentUSD != 0 || len(server.paths) != 0 {
		t.Errorf("report = %+v, %v after %d requests; want one failure, no request and nothing spent", report, err, len(server.paths))
	}
	if readErr != nil || len(records) != 1 || records[0].Reason != "no-key" || records[0].CountedUSD != 0 {
		t.Errorf("records = %+v, %v; want one no-key failure counted at $0", records, readErr)
	}
}

func TestPercentileIsTheNearestRank(t *testing.T) {
	// Arrange: the nearest-rank worked example of the Wikipedia article
	// "Percentile", its list given here out of order.
	values := []int64{40, 15, 50, 20, 35}
	for _, test := range []struct {
		rank int
		want int64
	}{
		{rank: 5, want: 15},
		{rank: 30, want: 20},
		{rank: 40, want: 20},
		{rank: 50, want: 35},
		{rank: 100, want: 50},
	} {
		// Act
		got := percentile(values, test.rank)

		// Assert
		if got != test.want {
			t.Errorf("percentile(%v, %d) = %d, want %d", values, test.rank, got, test.want)
		}
	}
	if got := percentile(nil, 50); got != 0 {
		t.Errorf("percentile of no values = %d, want 0", got)
	}
}

func TestScoringRefusesARunWithNoBudget(t *testing.T) {
	// Arrange
	run := Scoring{Question: testQuestion, State: lowerState, Record: filepath.Join(t.TempDir(), "calls.jsonl"), WorstUSD: 0.25}

	// Act
	_, err := run.Run(context.Background(), []Item{{ID: "a", Input: "one", Label: "debug"}})

	// Assert
	if err == nil {
		t.Error("a run with no budget ran")
	}
}

func lowerState(input string) (string, error) { return strings.ToLower(input), nil }

func TestScoringRefusesASetWithAnInputItCannotAskAboutBeforeAnyCall(t *testing.T) {
	// Arrange
	server, calls := scoringStub(t, map[string]string{"one": chatReply("debug", 0.9)})
	run := scoring(server, filepath.Join(t.TempDir(), "calls.jsonl"), 5)
	run.State = func(input string) (string, error) {
		if input == "bad" {
			return "", errors.New("not a case")
		}
		return input, nil
	}

	// Act
	_, err := run.Run(context.Background(), []Item{{ID: "a", Input: "one", Label: "debug"}, {ID: "b", Input: "bad", Label: "debug"}})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "item b: not a case") || *calls != 0 {
		t.Errorf("err = %v after %d calls, want item b refused before any call", err, *calls)
	}
}
