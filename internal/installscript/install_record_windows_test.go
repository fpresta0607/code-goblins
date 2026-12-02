package installscript

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/installtest"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

// fetchedRecord is the record install.ps1 keeps of what it fetched, which the
// uninstall reads to leave or remove exactly that.
type fetchedRecord struct {
	Tools []struct {
		Name    string `json:"name"`
		Kind    string `json:"kind"`
		Package string `json:"package"`
	} `json:"tools"`
	Path   []string `json:"path"`
	Places []string `json:"places"`
}

// The install records each tool it installed with the package its own
// installer removes it by, and each of the tools' places that was not there
// before, never one that was: the uninstall never guesses. A gate home the
// user's NM_HOME names on the Dev Drive, made for the no-mistakes an earlier
// install fetched, is such a place. A second install adds to the record and
// names no tool twice.
func TestTheInstallRecordsWhatItFetchedAndNothingThatWasThere(t *testing.T) {
	// Arrange
	cmd, local, temp, profile := gateHomeInstall(t)
	if err := os.MkdirAll(filepath.Join(profile, ".pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	earlierRecord(t, local, noMistakesFetched)

	// Act
	first, record := run(t, cmd, local, temp)
	again := execx.Command(cmd.Path, cmd.Args[1:]...)
	again.Env, again.Dir = cmd.Env, cmd.Dir
	_, second := run(t, again, local, temp)

	// Assert
	packages := map[string]string{}
	for _, tool := range record.Tools {
		packages[tool.Name] = tool.Package
	}
	for name, want := range map[string]string{"codex": "@openai/codex", "pi": "@earendil-works/pi-coding-agent", "tasks-axi": "tasks-axi", "gh-axi": "gh-axi"} {
		if packages[name] != want {
			t.Errorf("the record names %s's package %q, want %q:\n%+v\n%s", name, packages[name], want, record, first)
		}
	}
	if _, ok := packages["claude"]; ok {
		t.Errorf("the record names Claude Code, whose installer failed: %+v", record)
	}
	if !slices.ContainsFunc(record.Places, func(place string) bool { return strings.EqualFold(place, filepath.Join(profile, ".codex")) }) {
		t.Errorf("the record's places are %v, want ~\\.codex, which the install made", record.Places)
	}
	if gateHome := gateHomeOf(local); !slices.ContainsFunc(record.Places, func(place string) bool { return strings.EqualFold(place, gateHome) }) {
		t.Errorf("the record's places are %v, want the gate home %s, which NM_HOME names on the Dev Drive", record.Places, gateHome)
	}
	if slices.ContainsFunc(record.Places, func(place string) bool { return strings.EqualFold(place, filepath.Join(profile, ".pi")) }) {
		t.Errorf("the record's places are %v, want no ~\\.pi, which was there before", record.Places)
	}
	names := map[string]int{}
	for _, tool := range second.Tools {
		names[tool.Name]++
	}
	for name, times := range names {
		if times != 1 {
			t.Errorf("a second install names %s %d times in the record", name, times)
		}
	}
	if len(second.Tools) < len(record.Tools) {
		t.Errorf("a second install dropped tools from the record: %+v, then %+v", record.Tools, second.Tools)
	}
}

// A gate home is the install's only when the no-mistakes it serves is and no
// gate home was there before: one for a no-mistakes of the person's, or one
// goblins install moved from ~\.no-mistakes, is never recorded, so the
// uninstall never removes it while no-mistakes stays.
func TestTheInstallRecordsNoGateHomeOfThePersons(t *testing.T) {
	for name, test := range map[string]struct {
		isNoMistakesTheInstalls, hadGateHome bool
	}{
		"no-mistakes is the person's own": {},
		"a gate home was there before":    {isNoMistakesTheInstalls: true, hadGateHome: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cmd, local, temp, profile := gateHomeInstall(t)
			if test.isNoMistakesTheInstalls {
				earlierRecord(t, local, noMistakesFetched)
			}
			profileHome := filepath.Join(profile, ".no-mistakes")
			if test.hadGateHome {
				if err := os.MkdirAll(profileHome, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			said, record := run(t, cmd, local, temp)

			// Assert
			if _, err := os.Stat(gateHomeOf(local)); err != nil {
				t.Fatalf("the install placed no gate home on the Dev Drive, which the test needs: %v\n%s", err, said)
			}
			if slices.ContainsFunc(record.Places, func(place string) bool {
				return strings.EqualFold(place, gateHomeOf(local)) || strings.EqualFold(place, profileHome)
			}) {
				t.Errorf("the record's places are %v, want no gate home, which is the person's", record.Places)
			}
		})
	}
}

// noMistakesFetched is the record of an install that fetched no-mistakes.
const noMistakesFetched = `{"tools":[{"name":"no-mistakes","kind":"release","package":""}]}`

// gateHomeInstall is a stripped install whose stand-in npm, as Codex
// installs, makes Codex's own folder, as the real one does, and places a
// gate home on the Dev Drive named by the user's NM_HOME, as goblins install
// places it, which the stand-in goblins does not. It returns the install,
// its local app data and temp folders, and its profile.
func gateHomeInstall(t *testing.T) (*exec.Cmd, string, string, string) {
	t.Helper()
	binary := standin.Bytes(t)
	base := installtest.ServeRelease(t, binary, fmt.Sprintf("%x  goblins.exe\n", sha256.Sum256(binary)))
	stubs := map[string]string{
		"git": "@exit /b 0\r\n",
		"gh":  "@exit /b 0\r\n",
		"npm": "@if \"%3\"==\"@openai/codex@0.160.1\" mkdir \"%USERPROFILE%\\.codex\" 2>nul\r\n" +
			"@if \"%3\"==\"@openai/codex@0.160.1\" powershell -NoProfile -NonInteractive -Command \"$f = $env:GOBLINS_USER_ENV_FILE; $v = @{}; if (Test-Path -LiteralPath $f) { (Get-Content -Raw -LiteralPath $f | ConvertFrom-Json).PSObject.Properties | ForEach-Object { $v[$_.Name] = $_.Value } }; $v['NM_HOME'] = Join-Path $env:LOCALAPPDATA 'DevDrive\\CodeGoblins\\no-mistakes'; New-Item -ItemType Directory -Force -Path $v['NM_HOME'] | Out-Null; [IO.File]::WriteAllText($f, (ConvertTo-Json -InputObject $v))\"\r\n" +
			"@exit /b 0\r\n",
	}
	internet := "function Invoke-WebRequest {\n" +
		"  [CmdletBinding()] param([string]$Uri, [string]$OutFile, [switch]$UseBasicParsing)\n" +
		"  if ($Uri.StartsWith('" + base + "/')) { Microsoft.PowerShell.Utility\\Invoke-WebRequest -Uri $Uri -OutFile $OutFile -UseBasicParsing; return }\n" +
		"  Set-Content -LiteralPath $OutFile -Value @(\"# installer from $Uri\", 'exit 1')\n" +
		"}\n"
	cmd, local, temp := installtest.StrippedCommand(t, base, stubs, installtest.WindowsPowerShell(), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
		internet+"Get-Content -Raw -LiteralPath '"+installScript(t)+"' | Invoke-Expression; exit $LASTEXITCODE")
	return cmd, local, temp, strings.TrimPrefix(envOf(cmd.Env, "USERPROFILE"), "USERPROFILE=")
}

// gateHomeOf is the gate home gateHomeInstall's stand-in npm places.
func gateHomeOf(local string) string {
	return filepath.Join(local, "DevDrive", "CodeGoblins", "no-mistakes")
}

// earlierRecord writes record as the one an earlier install left in the
// home's state folder.
func earlierRecord(t *testing.T, local, record string) {
	t.Helper()
	state := filepath.Join(local, "CodeGoblins", "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "fetched.json"), []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
}

// run runs a stripped install with a home's state folder in place, as goblins
// install makes it, and reads the record it left.
func run(t *testing.T, cmd *exec.Cmd, local, temp string) (string, fetchedRecord) {
	t.Helper()
	state := filepath.Join(local, "CodeGoblins", "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	printed, _ := cmd.CombinedOutput()
	said := installtest.Said(printed, temp)
	data, err := os.ReadFile(filepath.Join(state, "fetched.json"))
	if err != nil {
		t.Fatalf("the install wrote no record of what it fetched: %v\n%s", err, said)
	}
	var record fetchedRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("the record is not JSON: %v\n%s", err, data)
	}
	return said, record
}

func envOf(env []string, name string) string {
	for _, entry := range env {
		if strings.HasPrefix(strings.ToUpper(entry), strings.ToUpper(name)+"=") {
			return entry
		}
	}
	return ""
}
