//go:build windows || linux

package supervisor

import (
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/processor"
)

// CommitHolders reads every process's commit, its private memory, from one
// list of the machine's processes, and names the apps that hold the most
// (see topCommitHolders).
func CommitHolders() ([]CommitHolder, error) {
	processes, err := machineProcessList()
	if err != nil {
		return nil, err
	}
	return topCommitHolders(processes, commitHolderCount), nil
}

// processorMeter keeps the last reading of the processors' times, which the
// next is measured from, and when it was taken: the zero time before any.
type processorMeter struct {
	mu        sync.Mutex
	cores     []processor.Core
	times     []processorTime
	processes []processCommit
	at        time.Time
	last      Processors
}

var machineProcessors processorMeter

// MachineProcessors reads this machine's processor cores by kind and the
// share of its performance cores that sat idle since the last reading, which
// the supervisor takes every minute while work waits, or over a moment when
// there is no reading that recent (howToReadProcessors). On Windows it reads
// the cores of the first processor group, all of them on a machine of up to
// 64 threads, and on Linux every core online.
func MachineProcessors() (Processors, error) {
	return machineProcessors.read()
}

func (m *processorMeter) read() (Processors, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cores == nil {
		cores, err := processor.MachineCores()
		if err != nil {
			return Processors{}, err
		}
		m.cores = cores
	}
	window := time.Since(m.at)
	switch howToReadProcessors(!m.at.IsZero(), window) {
	case repeatLast:
		return m.last, nil
	case watchAMoment:
		times, err := machineProcessorTimes()
		if err != nil {
			return Processors{}, err
		}
		// Who was busy is a courtesy to the tip: a process list that cannot
		// be read names nobody and holds no reading back.
		m.times, m.processes, window = times, nil, processorMoment
		if processes, err := machineProcessList(); err == nil {
			m.processes = processes
		}
		time.Sleep(processorMoment)
	}
	times, err := machineProcessorTimes()
	if err != nil {
		return Processors{}, err
	}
	processors, err := readProcessors(m.cores, m.times, times)
	if err != nil {
		// The cores may have changed since they were read, as when a thread
		// is taken offline on Linux: the next reading reads them again, and
		// watches a moment of its own.
		m.cores, m.at = nil, time.Time{}
		return Processors{}, err
	}
	processes, err := machineProcessList()
	if err == nil && m.processes != nil {
		processors.Busiest = busiestApps(m.processes, processes, window)
	}
	m.times, m.processes, m.at, m.last = times, processes, time.Now(), processors
	return processors, nil
}
