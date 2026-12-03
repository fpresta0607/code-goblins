package shipped

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewLandingReadsTheRepositoryAndNumberFromThePullRequestAddress(t *testing.T) {
	for _, test := range []struct {
		name    string
		url     string
		want    Landing
		wantErr bool
	}{
		{"a github pull request", "https://github.com/o/r/pull/13", Landing{Repository: "o/r", Number: 13, URL: "https://github.com/o/r/pull/13", Title: "T"}, false},
		{"another host is refused", "https://git.example/o/r/pull/13", Landing{}, true},
		{"not a pull request is refused", "https://github.com/o/r/issues/13", Landing{}, true},
		{"a number that is not one is refused", "https://github.com/o/r/pull/x", Landing{}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := NewLanding(test.url, "T")
			if (err != nil) != test.wantErr || got != test.want {
				t.Errorf("NewLanding(%q) = %+v (%v), want %+v, error %t", test.url, got, err, test.want, test.wantErr)
			}
		})
	}
}

func TestALandingWrittenToTheInboxIsReadBack(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	landing := Landing{Repository: "o/r", Number: 13, URL: "https://github.com/o/r/pull/13", Title: "fix: a thing"}

	// Act
	writeErr := WriteLanding(stateDir, landing)
	filed, readErr := ReadInbox(stateDir)

	// Assert
	if writeErr != nil || readErr != nil || len(filed) != 1 || filed[0].Landing != landing {
		t.Fatalf("inbox = %+v (write %v, read %v), want the one landing", filed, writeErr, readErr)
	}
	if _, err := os.Stat(filed[0].Path); err != nil || filepath.Dir(filed[0].Path) != Inbox(stateDir) {
		t.Errorf("landing file %q (%v), want it in %s", filed[0].Path, err, Inbox(stateDir))
	}
}

func TestAnEmptyInboxReadsNothing(t *testing.T) {
	filed, err := ReadInbox(t.TempDir())
	if err != nil || len(filed) != 0 {
		t.Errorf("ReadInbox = %+v (%v), want nothing and no error", filed, err)
	}
}

func TestAnUnreadableLandingIsNamedAndTheRestAreRead(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	if err := WriteLanding(stateDir, Landing{Repository: "o/r", Number: 1, URL: "https://github.com/o/r/pull/1"}); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(Inbox(stateDir), "broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	filed, err := ReadInbox(stateDir)

	// Assert
	if len(filed) != 2 || err != nil {
		t.Fatalf("ReadInbox = %+v (%v), want both files listed", filed, err)
	}
	var unreadable []Filed
	for _, file := range filed {
		if file.Err != nil {
			unreadable = append(unreadable, file)
		}
	}
	if len(unreadable) != 1 || unreadable[0].Path != broken {
		t.Errorf("unreadable = %+v, want only %s", unreadable, broken)
	}
}
