package fleettree

import "github.com/fpresta0607/code-goblins/internal/proc"

// Processes lists every running process from /proc, with the processor time
// each used itself and its private memory in RAM.
func Processes() ([]Process, error) {
	samples, err := proc.Samples()
	if err != nil {
		return nil, err
	}
	processes := make([]Process, len(samples))
	for index, sample := range samples {
		processes[index] = Process{
			PID:       sample.PID,
			ParentPID: sample.ParentPID,
			Exe:       sample.Name,
			Created:   int64(sample.StartTicks),
			Started:   sample.Start,
			CPU:       sample.CPU,
			Memory:    sample.PrivateBytes,
		}
	}
	return processes, nil
}
