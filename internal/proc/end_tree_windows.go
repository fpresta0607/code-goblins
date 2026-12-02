package proc

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// endTreePasses bounds how often EndTree reads the machine's processes again
// for those a process of the tree started before it ended.
const endTreePasses = 5

// EndTree ends each process of tree, as ProcessTree reads it, while it is
// still the process that started when its entry did, so a reused pid never
// ends another program, and returns those it ended. A process one of them
// started before it ended is ended too, so a tree that grows while it ends
// leaves nothing running. Each process is tried once, so one that cannot be
// ended is named once, for what kept it running.
func EndTree(tree []ServiceProcess) ([]Entry, error) {
	next := make([]Entry, 0, len(tree))
	for _, process := range tree {
		next = append(next, Entry{PID: process.PID, ParentPID: process.ParentPID, ExeBase: process.ExeBase, Start: process.Start})
	}
	var ended []Entry
	var failed []error
	lived := map[int]struct{ start, end time.Time }{}
	isTried := map[int]bool{}
	for pass := 0; len(next) > 0; pass++ {
		if pass == endTreePasses {
			for _, process := range next {
				failed = append(failed, fmt.Errorf("%s (pid %d) started as the tree ended, and runs on", process.ExeBase, process.PID))
			}
			break
		}
		for _, process := range next {
			isTried[process.PID] = true
			isEnded, err := endTreeMember(process)
			if err != nil {
				failed = append(failed, fmt.Errorf("%s (pid %d): %w", process.ExeBase, process.PID, err))
			}
			if isEnded {
				ended = append(ended, process)
				lived[process.PID] = struct{ start, end time.Time }{process.Start, time.Now()}
			}
		}
		running, err := Processes()
		if err != nil {
			return ended, errors.Join(append(failed, err)...)
		}
		next = slices.DeleteFunc(running, func(process Entry) bool {
			parent, isChild := lived[process.ParentPID]
			return !isChild || isTried[process.PID] || process.Start.Before(parent.start) || process.Start.After(parent.end)
		})
	}
	return ended, errors.Join(failed...)
}

// endTreeMember ends process and says whether it did. One that exited
// already, or whose pid another program took, is left. One that is ending
// already refuses to be ended, as one does whose console ended with the host
// above it, and counts as ended once it exits within endingWait.
func endTreeMember(process Entry) (bool, error) {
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
