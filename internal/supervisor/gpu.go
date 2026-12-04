package supervisor

import (
	"errors"
	"regexp"
	"strconv"
)

// ErrNoGPU is a machine with no graphics adapter to read: a server, a
// virtual machine whose only renderer is Windows' software one, or a
// platform the fleet does not read them on.
var ErrNoGPU = errors.New("this machine has no graphics adapter to read")

// GPU is the machine's graphics adapters and how much of each one's own
// memory is in use.
type GPU struct {
	Adapters []GPUAdapter `json:"adapters"`
}

// GPUAdapter is one graphics adapter: its own dedicated memory and how much
// of it is in use, in bytes, and the app holding most of it with how much,
// "" and 0 when none does or it has ended. An adapter that borrows the
// system's memory, as integrated graphics does, has little or none of its
// own.
type GPUAdapter struct {
	Name          string `json:"name"`
	Memory        uint64 `json:"memory"`
	MemoryUsed    uint64 `json:"memory_used"`
	Busiest       string `json:"busiest,omitempty"`
	BusiestMemory uint64 `json:"busiest_memory,omitempty"`
}

// gpuAdapter is an adapter as Windows names it, with the number its
// counters carry and the bytes of its own memory.
type gpuAdapter struct {
	luid   uint64
	name   string
	memory uint64
}

// gpuMemoryUse is the bytes of an adapter's own memory that the adapter, or
// one program on it, holds, under the name Windows gives that counter.
type gpuMemoryUse struct {
	instance string
	bytes    float64
}

// gpuAdapterName and gpuProgramName take apart the names of an adapter's
// and a program's use of its memory, such as luid_0x00000000_0x0001517D_phys_0
// and pid_7692_luid_0x00000000_0x0001517D_phys_0: the program, then the two
// halves of the adapter's number, high then low.
var (
	gpuAdapterName = regexp.MustCompile(`^luid_0x([0-9A-Fa-f]{1,8})_0x([0-9A-Fa-f]{1,8})_phys_\d+$`)
	gpuProgramName = regexp.MustCompile(`^pid_(\d+)_luid_0x([0-9A-Fa-f]{1,8})_0x([0-9A-Fa-f]{1,8})_phys_\d+$`)
)

// adapterNumber is the adapter number the two hex halves name.
func adapterNumber(high, low string) (uint64, bool) {
	highValue, highErr := strconv.ParseUint(high, 16, 32)
	lowValue, lowErr := strconv.ParseUint(low, 16, 32)
	return highValue<<32 | lowValue, highErr == nil && lowErr == nil
}

// readGPU makes of each adapter's and each program's use of adapters' own
// memory how much of each adapter's is in use, never past all of it, and the
// program holding the most of it. A use of an adapter not among adapters, as
// of Windows' software renderer, counts for nothing, and a machine with no
// adapter has no reading: ErrNoGPU, never a GPU of no adapters, which a board
// would draw as a meter of nothing.
func readGPU(adapters []gpuAdapter, used, held []gpuMemoryUse, program func(pid uint32) string) (GPU, error) {
	if len(adapters) == 0 {
		return GPU{}, ErrNoGPU
	}
	inUse := map[uint64]float64{}
	for _, one := range used {
		if match := gpuAdapterName.FindStringSubmatch(one.instance); match != nil {
			if luid, ok := adapterNumber(match[1], match[2]); ok {
				inUse[luid] += one.bytes
			}
		}
	}
	type holder struct {
		pid   uint32
		bytes float64
	}
	most := map[uint64]holder{}
	for _, one := range held {
		match := gpuProgramName.FindStringSubmatch(one.instance)
		if match == nil {
			continue
		}
		pid, pidErr := strconv.ParseUint(match[1], 10, 32)
		luid, ok := adapterNumber(match[2], match[3])
		if pidErr != nil || !ok || one.bytes <= most[luid].bytes {
			continue
		}
		most[luid] = holder{pid: uint32(pid), bytes: one.bytes}
	}
	gpu := GPU{Adapters: make([]GPUAdapter, 0, len(adapters))}
	for _, adapter := range adapters {
		reading := GPUAdapter{Name: adapter.name, Memory: adapter.memory, MemoryUsed: min(uint64(max(inUse[adapter.luid], 0)), adapter.memory)}
		if top := most[adapter.luid]; top.bytes > 0 {
			if name := program(top.pid); name != "" {
				reading.Busiest, reading.BusiestMemory = name, uint64(top.bytes)
			}
		}
		gpu.Adapters = append(gpu.Adapters, reading)
	}
	return gpu, nil
}
