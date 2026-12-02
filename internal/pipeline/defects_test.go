package pipeline

import (
	"slices"
	"strings"
	"testing"
)

func TestDefectsNamesEachAcceptedFindingOnlyTheCEOMayAcceptWhileCyclesRemain(t *testing.T) {
	for _, test := range []struct {
		name    string
		finding string
		want    []string
	}{
		{name: "a warning", finding: `{"id":"f","action":"ask-user","severity":"warning","description":"the doc names the old flag"}`},
		{name: "an info", finding: `{"id":"f","action":"auto-fix","severity":"info"}`},
		{name: "a warning in a category that is no defect", finding: `{"id":"f","action":"auto-fix","severity":"warning","category":"simplification"}`},
		{name: "an error", finding: `{"id":"f","action":"auto-fix","severity":"error"}`, want: []string{"f at error severity"}},
		{name: "no severity", finding: `{"id":"f","action":"auto-fix"}`, want: []string{"f with no severity"}},
		{name: "a correctness warning", finding: `{"id":"f","action":"ask-user","severity":"warning","category":"correctness"}`, want: []string{"f raised as correctness"}},
		{name: "a security info", finding: `{"id":"f","action":"auto-fix","severity":"info","category":"Security"}`, want: []string{"f raised as Security"}},
		{name: "a regression of any kind", finding: `{"id":"f","action":"ask-user","severity":"warning","category":"ux-regression"}`, want: []string{"f raised as ux-regression"}},
		{name: "a warning with a failing input", finding: `{"id":"f","action":"auto-fix","severity":"warning","failing_input":"a brief of kind ship","wrong_result":"it routes as scout"}`, want: []string{"f with a failing input"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			gate := Gate{Findings: `{"findings":[` + test.finding + `,{"id":"other","action":"auto-fix","severity":"error"}]}`}

			// Act
			defects, err := Defects(gate, []string{"f"})

			// Assert
			if err != nil || !slices.Equal(defects, test.want) {
				t.Errorf("Defects = %q, %v; want %q, and nothing said of a finding not accepted", defects, err, test.want)
			}
		})
	}
}

func TestDefectsRefusesFindingsItCannotRead(t *testing.T) {
	// Act
	_, err := Defects(Gate{Findings: "not json"}, []string{"f"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "invalid findings evidence") {
		t.Errorf("err = %v, want the findings refused as invalid evidence", err)
	}
}
