package proc

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/windows"
)

// EndTree ends each process of tree, as ProcessTree reads it, while it is
// still the process that started when its entry did, so a reused pid never
// ends another program, and returns those it ended.
func EndTree(tree []ServiceProcess) ([]Entry, error) {
	var ended []Entry
	var failed []error
	for _, process := range tree {
		isEnded, err := endTreeMember(process)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s (pid %d): %w", process.ExeBase, process.PID, err))
		}
		if isEnded {
			ended = append(ended, Entry{PID: process.PID, ParentPID: process.ParentPID, ExeBase: process.ExeBase, Start: process.Start})
		}
	}
	return ended, errors.Join(failed...)
}

// endTreeMember ends process and says whether it did. One that exited
// already, or whose pid another program took, is left. One that is ending
// already refuses to be ended, as one does whose console ended with the host
// above it, and counts as ended once it exits within endingWait.
func endTreeMember(process ServiceProcess) (bool, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(process.PID))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(handle)
	if createdAt(syscall.Handle(handle), process.PID, process.Start) != nil {
		return false, nil
	}
	if err := windows.TerminateProcess(handle, 1); err != nil {
		if event, waitErr := windows.WaitForSingleObject(handle, uint32(endingWait.Milliseconds())); waitErr != nil || event != windows.WAIT_OBJECT_0 {
			return false, err
		}
	}
	return true, nil
}
