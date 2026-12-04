package supervisor

import (
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	pdh                         = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery                = pdh.NewProc("PdhOpenQueryW")
	pdhCloseQuery               = pdh.NewProc("PdhCloseQuery")
	pdhAddEnglishCounter        = pdh.NewProc("PdhAddEnglishCounterW")
	pdhCollectQueryData         = pdh.NewProc("PdhCollectQueryData")
	pdhGetFormattedCounterArray = pdh.NewProc("PdhGetFormattedCounterArrayW")
)

const (
	// gpuAdapterMemoryCounter is the bytes of each adapter's own memory in
	// use, and gpuProgramMemoryCounter each program's on each adapter, by
	// their English names whatever Windows' language.
	gpuAdapterMemoryCounter = `\GPU Adapter Memory(*)\Dedicated Usage`
	gpuProgramMemoryCounter = `\GPU Process Memory(*)\Dedicated Usage`
	pdhFormatDouble         = 0x00000200
	pdhMoreData             = 0x800007D2
	// softwareVendor and softwareDevice are Windows' own software renderer,
	// which draws on the processors and is no graphics adapter.
	softwareVendor = 0x1414
	softwareDevice = 0x8c
)

// pdhItem is one PDH_FMT_COUNTERVALUE_ITEM_W holding a double.
type pdhItem struct {
	name   *uint16
	status uint32
	_      uint32
	value  float64
}

// gpuMeter keeps Windows' query of the adapters' memory open between
// readings, and the last reading and when it was taken: the zero time
// before any.
type gpuMeter struct {
	mu       sync.Mutex
	query    uintptr
	adapters uintptr
	programs uintptr
	at       time.Time
	last     GPU
}

var machineGPU gpuMeter

// MachineGPU reads this machine's graphics adapters and how much of each
// one's own memory is in use, or gives the last reading again while it is
// under processorWindow old, as the CPU meter does.
func MachineGPU() (GPU, error) {
	return machineGPU.read()
}

func (m *gpuMeter) read() (GPU, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.query == 0 {
		var query, adapters, programs uintptr
		if status, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&query))); status != 0 {
			return GPU{}, fmt.Errorf("open the query of the graphics adapters' memory: status %#x", status)
		}
		for _, counter := range []struct {
			path   string
			handle *uintptr
		}{{gpuAdapterMemoryCounter, &adapters}, {gpuProgramMemoryCounter, &programs}} {
			path, err := windows.UTF16PtrFromString(counter.path)
			if err != nil {
				return GPU{}, err
			}
			if status, _, _ := pdhAddEnglishCounter.Call(query, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(counter.handle))); status != 0 {
				// The next reading opens a query of its own, so this one
				// closes rather than staying open unused.
				_, _, _ = pdhCloseQuery.Call(query)
				return GPU{}, fmt.Errorf("%w (status %#x)", ErrNoGPU, status)
			}
		}
		m.query, m.adapters, m.programs = query, adapters, programs
	}
	if !m.at.IsZero() && time.Since(m.at) < processorWindow {
		return m.last, nil
	}
	if status, _, _ := pdhCollectQueryData.Call(m.query); status != 0 {
		return GPU{}, fmt.Errorf("%w (collecting: status %#x)", ErrNoGPU, status)
	}
	used, err := counterValues(m.adapters)
	if err != nil {
		return GPU{}, err
	}
	held, err := counterValues(m.programs)
	if err != nil {
		return GPU{}, err
	}
	adapters, err := machineGPUAdapters()
	if err != nil {
		return GPU{}, err
	}
	// The app a program belongs to names it, as for the commit holders: a
	// hidden window's renderer counts as the app whose window it is.
	names := map[uint32]string{}
	if processes, err := machineProcessList(); err == nil {
		app := appNames(processes)
		for _, process := range processes {
			names[process.pid] = app(process)
		}
	}
	gpu, err := readGPU(adapters, used, held, func(pid uint32) string { return names[pid] })
	if err != nil {
		return GPU{}, err
	}
	m.at, m.last = time.Now(), gpu
	return gpu, nil
}

// counterValues reads each instance of counter from the last collection.
func counterValues(counter uintptr) ([]gpuMemoryUse, error) {
	var size, count uint32
	status, _, _ := pdhGetFormattedCounterArray.Call(counter, pdhFormatDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if status == 0 || size == 0 {
		return nil, nil
	}
	if status != pdhMoreData {
		return nil, fmt.Errorf("size the graphics adapters' memory: status %#x", status)
	}
	buffer := make([]byte, size)
	if status, _, _ := pdhGetFormattedCounterArray.Call(counter, pdhFormatDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buffer[0]))); status != 0 {
		return nil, fmt.Errorf("read the graphics adapters' memory: status %#x", status)
	}
	items := unsafe.Slice((*pdhItem)(unsafe.Pointer(&buffer[0])), count)
	uses := make([]gpuMemoryUse, 0, count)
	for _, item := range items {
		// 0 is valid data and 1 new data; anything else is no reading.
		if item.status > 1 || item.name == nil {
			continue
		}
		uses = append(uses, gpuMemoryUse{instance: windows.UTF16PtrToString(item.name), bytes: item.value})
	}
	return uses, nil
}

// machineGPUAdapters lists the graphics adapters Windows saw at this start
// of the machine, by the number their counters carry, with the bytes of their
// own memory: Windows keeps one record for each under its DirectX key,
// stamped with when it last saw it, and the key itself carries the stamp of
// this start.
func machineGPUAdapters() ([]gpuAdapter, error) {
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\DirectX`, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		return nil, fmt.Errorf("read the graphics adapters: %w", err)
	}
	defer root.Close()
	seen, _, err := root.GetIntegerValue("LastSeen")
	if err != nil {
		return nil, fmt.Errorf("read when Windows last saw its graphics adapters: %w", err)
	}
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, fmt.Errorf("list the graphics adapters: %w", err)
	}
	var adapters []gpuAdapter
	for _, name := range names {
		key, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		luid, _, luidErr := key.GetIntegerValue("AdapterLuid")
		description, _, descriptionErr := key.GetStringValue("Description")
		last, _, lastErr := key.GetIntegerValue("LastSeen")
		vendor, _, _ := key.GetIntegerValue("VendorId")
		device, _, _ := key.GetIntegerValue("DeviceId")
		memory, _, _ := key.GetIntegerValue("DedicatedVideoMemory")
		key.Close()
		if luidErr != nil || descriptionErr != nil || lastErr != nil || last != seen || vendor == softwareVendor && device == softwareDevice {
			continue
		}
		adapters = append(adapters, gpuAdapter{luid: luid, name: description, memory: memory})
	}
	return adapters, nil
}
