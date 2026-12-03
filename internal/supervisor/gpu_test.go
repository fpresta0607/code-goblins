package supervisor

import (
	"errors"
	"testing"
)

const gibibyte = 1 << 30

// overlordsAdapters are the Overlord's two graphics adapters, as Windows
// names them, numbers them and sizes their own memory: his Intel adapter
// borrows the system's memory beside its 128 MB, and his NVIDIA adapter has
// 7.7 GB of its own.
func overlordsAdapters() []gpuAdapter {
	return []gpuAdapter{
		{luid: 0x14d79, name: "Intel(R) Graphics", memory: 128 << 20},
		{luid: 0x1517d, name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8_279_556_096},
	}
}

func programNames(names map[uint32]string) func(uint32) string {
	return func(pid uint32) string { return names[pid] }
}

// On 2026-12-03 the Overlord asked for the GPU in gigabytes rather than a
// share of its busy time (#3385). Each adapter reads its own memory and how
// much of it is in use, never past full, and the program holding most of it
// with how much. A machine reads as the adapters it has: two as his, one, or
// none.
func TestReadGPUTakesEachAdaptersMemoryAndTheProgramHoldingMostOfIt(t *testing.T) {
	for _, test := range []struct {
		name       string
		adapters   []gpuAdapter
		used, held []gpuMemoryUse
		want       []GPUAdapter
	}{
		{
			name:     "two adapters, two programs on one and none on the other",
			adapters: overlordsAdapters(),
			used: []gpuMemoryUse{
				{instance: "luid_0x00000000_0x0001517d_phys_0", bytes: 2.5 * gibibyte},
				{instance: "luid_0x00000000_0x00014d79_phys_0", bytes: 0},
			},
			held: []gpuMemoryUse{
				{instance: "pid_7692_luid_0x00000000_0x0001517D_phys_0", bytes: 0.5 * gibibyte},
				{instance: "pid_29156_luid_0x00000000_0x0001517D_phys_0", bytes: 1.75 * gibibyte},
				{instance: "pid_29156_luid_0x00000000_0x00014D79_phys_0", bytes: 0},
			},
			want: []GPUAdapter{
				{Name: "Intel(R) Graphics", Memory: 128 << 20},
				{Name: "NVIDIA GeForce RTX 5060 Laptop GPU", Memory: 8_279_556_096, MemoryUsed: 2.5 * gibibyte, Busiest: "chrome.exe", BusiestMemory: 1.75 * gibibyte},
			},
		},
		{
			name:     "two adapters, memory counted past full reads as full",
			adapters: overlordsAdapters(),
			used:     []gpuMemoryUse{{instance: "luid_0x00000000_0x00014d79_phys_0", bytes: 200 << 20}},
			want: []GPUAdapter{
				{Name: "Intel(R) Graphics", Memory: 128 << 20, MemoryUsed: 128 << 20},
				{Name: "NVIDIA GeForce RTX 5060 Laptop GPU", Memory: 8_279_556_096},
			},
		},
		{
			name:     "two adapters, an adapter Windows does not name, a name that is no adapter and a program that ended",
			adapters: overlordsAdapters(),
			used: []gpuMemoryUse{
				{instance: "luid_0x00000000_0x00015148_phys_0", bytes: gibibyte},
				{instance: "_Total", bytes: 9 * gibibyte},
				{instance: "luid_0x00000000_0x0001517d_phys_0", bytes: gibibyte},
			},
			held: []gpuMemoryUse{
				{instance: "pid_4_luid_0x00000000_0x00015148_phys_0", bytes: gibibyte},
				{instance: "pid_555_luid_0x00000000_0x0001517D_phys_0", bytes: 0.5 * gibibyte},
			},
			want: []GPUAdapter{
				{Name: "Intel(R) Graphics", Memory: 128 << 20},
				{Name: "NVIDIA GeForce RTX 5060 Laptop GPU", Memory: 8_279_556_096, MemoryUsed: gibibyte},
			},
		},
		{
			name:     "two adapters, nothing in use",
			adapters: overlordsAdapters(),
			want: []GPUAdapter{
				{Name: "Intel(R) Graphics", Memory: 128 << 20},
				{Name: "NVIDIA GeForce RTX 5060 Laptop GPU", Memory: 8_279_556_096},
			},
		},
		{
			name:     "one adapter",
			adapters: overlordsAdapters()[:1],
			used:     []gpuMemoryUse{{instance: "luid_0x00000000_0x00014d79_phys_0", bytes: 64 << 20}},
			held:     []gpuMemoryUse{{instance: "pid_7692_luid_0x00000000_0x00014D79_phys_0", bytes: 48 << 20}},
			want:     []GPUAdapter{{Name: "Intel(R) Graphics", Memory: 128 << 20, MemoryUsed: 64 << 20, Busiest: "msedgewebview2.exe", BusiestMemory: 48 << 20}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got, err := readGPU(test.adapters, test.used, test.held, programNames(map[uint32]string{7692: "msedgewebview2.exe", 29156: "chrome.exe"}))

			// Assert
			if err != nil {
				t.Fatalf("readGPU: %v", err)
			}
			if len(got.Adapters) != len(test.want) {
				t.Fatalf("adapters = %+v, want %+v", got.Adapters, test.want)
			}
			for index, want := range test.want {
				if got.Adapters[index] != want {
					t.Errorf("adapter %d = %+v, want %+v", index, got.Adapters[index], want)
				}
			}
		})
	}
}

// On 2026-10-09 CI's machine, which counts graphics memory but has no
// adapter besides Windows' software renderer, read as a GPU with no adapters,
// which a board would have drawn as a meter of nothing. A machine with no
// adapter has no GPU reading at all, whatever its counters hold.
func TestReadGPUOnAMachineWithNoAdapterIsNoReading(t *testing.T) {
	for _, test := range []struct {
		name string
		used []gpuMemoryUse
	}{
		{"its software renderer in use", []gpuMemoryUse{{instance: "luid_0x00000000_0x00015148_phys_0", bytes: gibibyte}}},
		{"nothing in use", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got, err := readGPU(nil, test.used, nil, programNames(nil))

			// Assert
			if !errors.Is(err, ErrNoGPU) {
				t.Fatalf("readGPU = %+v, %v, want ErrNoGPU", got, err)
			}
		})
	}
}
