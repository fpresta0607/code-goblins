//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
)

// restartTaskName names the one-time task goblins restart starts Code
// Goblins again with, in his signed-in session.
const restartTaskName = "Code Goblins restart"

// restartStartWait is how long goblins restart waits for the board to
// answer once its task started Code Goblins in his session.
var restartStartWait = time.Minute

// startInSession starts Code Goblins again in his signed-in session, as Start
// at login does, so it comes back with his desktop and his saved sign-ins
// (#3314).
func startInSession(h home.Home) (bool, error) {
	return startInSessionBy(context.Background(), execx.OSRunner{}, h, boardStartAtLogin(h).StartsAtLogin)
}

// startInSessionBy registers a task that runs the desktop window in his
// session, with no time limit, runs it now, waits at most restartStartWait
// for the board to answer, and removes the task. A command over SSH runs
// outside his desktop, so a supervisor started from it would have neither.
// When the board does not answer, nobody is signed in to run it, and Start at
// login starts Code Goblins at the next sign-in.
func startInSessionBy(ctx context.Context, commands execx.Runner, h home.Home, startsAtLogin func() (bool, string, error)) (bool, error) {
	window := filepath.Join(h.Bin(), windowProgram)
	if _, err := os.Stat(window); err != nil {
		return false, fmt.Errorf("this home holds no desktop app to start in his session: %w", err)
	}
	name := powerShellQuoted(restartTaskName)
	started := sessionTaskScript(`$action = New-ScheduledTaskAction -Execute ` + powerShellQuoted(window) + ` -Argument '--background'
$principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
$null = Register-ScheduledTask -TaskName ` + name + ` -Action $action -Principal $principal -Settings $settings -Force -ErrorAction Stop
Start-ScheduledTask -TaskName ` + name + ` -ErrorAction Stop`)
	_, err := runSessionTask(ctx, commands, started)
	if err == nil {
		for deadline := time.Now().Add(restartStartWait); time.Now().Before(deadline); time.Sleep(quitLook) {
			if record, readErr := readBoardRecord(h.State); readErr == nil && boardAlive(ctx, record) == nil {
				break
			}
		}
	}
	_, removeErr := runSessionTask(ctx, commands, sessionTaskScript(`Unregister-ScheduledTask -TaskName `+name+` -Confirm:$false -ErrorAction Stop`))
	if err != nil {
		return false, err
	}
	if record, readErr := readBoardRecord(h.State); readErr == nil && boardAlive(ctx, record) == nil {
		return true, removeErr
	}
	isOn, unavailable, loginErr := startsAtLogin()
	switch {
	case loginErr != nil:
		return false, errors.Join(loginErr, removeErr)
	case !isOn && unavailable != "":
		return false, errors.Join(fmt.Errorf("it did not start in a signed-in session here, and %s", unavailable), removeErr)
	case !isOn:
		return false, errors.Join(errors.New("it did not start in a signed-in session here, and Start at login is off, so it starts when Code Goblins is next opened there"), removeErr)
	}
	return false, removeErr
}

// sessionTaskScript is a PowerShell script that stops at its first error.
func sessionTaskScript(body string) string {
	return "$ErrorActionPreference = 'Stop'\n" + body
}

// runSessionTask runs a PowerShell script for the session task, hidden.
func runSessionTask(ctx context.Context, commands execx.Runner, script string) (string, error) {
	result, err := commands.Run(ctx, execx.Request{
		Name: "powershell",
		Args: []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script},
	})
	if err != nil {
		return "", err
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("the task that starts Code Goblins in his session: %s", strings.TrimSpace(string(result.Stderr)))
	}
	return string(result.Stdout), nil
}

// powerShellQuoted quotes text for PowerShell, in single quotes, which
// expand nothing.
func powerShellQuoted(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}
