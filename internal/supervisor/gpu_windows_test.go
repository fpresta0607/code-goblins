package supervisor

import (
	"errors"
	"testing"
)

// A machine reads as what it has. One with graphics adapters names each with
// its own memory and how much of it is in use: the Overlord's read 0.1 GB of
// its Intel adapter's own and 0.08 of its NVIDIA adapter's 7.7 GB in use on
// 2026-12-03. One with none, as CI's virtual
// machines, which count graphics engines yet have no adapter besides
// Windows' software renderer, reads ErrNoGPU and no adapters. On 2026-10-09
// CI's read as a GPU of no adapters and failed this test, which then took any
// machine whose engines Windows counts to have an adapter.
func TestMachineGPUReadsThisMachine(t *testing.T) {
	// Act
	gpu, err := MachineGPU()

	// Assert
	if errors.Is(err, ErrNoGPU) {
		if len(gpu.Adapters) != 0 {
			t.Fatalf("MachineGPU = %+v with %v, want no adapters beside that error", gpu, err)
		}
		t.Logf("this machine has no graphics adapter: %v", err)
		return
	}
	if err != nil {
		t.Fatalf("MachineGPU: %v", err)
	}
	t.Logf("this machine reads %+v", gpu)
	if len(gpu.Adapters) == 0 {
		t.Fatal("MachineGPU read a GPU of no adapters, want ErrNoGPU for a machine with none")
	}
	for _, adapter := range gpu.Adapters {
		if adapter.Name == "" || adapter.MemoryUsed > adapter.Memory {
			t.Errorf("adapter = %+v, want a named adapter with no more of its memory in use than it has", adapter)
		}
	}
}
