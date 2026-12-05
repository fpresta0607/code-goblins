package supervisor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectLaneOverrideKeepsFleetStartFloor(t *testing.T) {
	directory := t.TempDir()
	projectDirectory := filepath.Join(directory, "projects", "project")
	if err := os.MkdirAll(projectDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(directory, "routing.json"):        `{"start_floor_percent":12,"default_lane":"build","lanes":{"build":{"harness":"codex"}}}`,
		filepath.Join(projectDirectory, "project.json"): `{"project":"project","routing":{"default_lane":"local","lanes":{"local":{"harness":"claude","model":"sonnet"}}}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	inputs, err := LoadRouteInputs(directory, filepath.Join(directory, "checkouts", "project"))
	if err != nil || inputs.Table.DefaultLane != "local" || inputs.Table.StartFloorPercent != 12 {
		t.Fatalf("inputs=%+v err=%v", inputs, err)
	}
}

func TestLoadRouteInputsAsksDecideOnlyForTheProjectsItsBlockNames(t *testing.T) {
	for _, test := range []struct {
		name     string
		projects string
		checkout string
		isOn     bool
	}{
		{name: "no list asks for every project", checkout: "client", isOn: true},
		{name: "a project the list names", projects: `["home","tools"]`, checkout: "home", isOn: true},
		{name: "a project the list leaves out", projects: `["home","tools"]`, checkout: "client"},
		{name: "no project with a list", projects: `["home"]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			directory := t.TempDir()
			block := `{"model":"m","key_env":"K","uses":{"kind":true}`
			if test.projects != "" {
				block += `,"projects":` + test.projects
			}
			if err := os.WriteFile(filepath.Join(directory, "routing.json"), []byte(`{"default_lane":"build","lanes":{"build":{"harness":"codex"}},"decide":`+block+`}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			checkout := ""
			if test.checkout != "" {
				checkout = filepath.Join(directory, "checkouts", test.checkout)
			}

			// Act
			inputs, err := LoadRouteInputs(directory, checkout)

			// Assert
			if err != nil || inputs.Decide.IsOn() != test.isOn {
				t.Errorf("decide on = %v, %v; want %v", inputs.Decide.IsOn(), err, test.isOn)
			}
		})
	}
}
