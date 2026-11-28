//go:build windows

package collector

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procPdhGetFormattedCounterArrayW = modPdh.NewProc("PdhGetFormattedCounterArrayW")

	modDxgi                = windows.NewLazySystemDLL("dxgi.dll")
	procCreateDXGIFactory1 = modDxgi.NewProc("CreateDXGIFactory1")

	modNvml                               = windows.NewLazySystemDLL("nvml.dll")
	procNvmlInit_v2                       = modNvml.NewProc("nvmlInit_v2")
	procNvmlInit                          = modNvml.NewProc("nvmlInit")
	procNvmlDeviceGetCount_v2             = modNvml.NewProc("nvmlDeviceGetCount_v2")
	procNvmlDeviceGetCount                = modNvml.NewProc("nvmlDeviceGetCount")
	procNvmlDeviceGetHandleByIndex_v2     = modNvml.NewProc("nvmlDeviceGetHandleByIndex_v2")
	procNvmlDeviceGetHandleByIndex        = modNvml.NewProc("nvmlDeviceGetHandleByIndex")
	procNvmlDeviceGetName                 = modNvml.NewProc("nvmlDeviceGetName")
	procNvmlDeviceGetUtilizationRates     = modNvml.NewProc("nvmlDeviceGetUtilizationRates")
	procNvmlDeviceGetMemoryInfo           = modNvml.NewProc("nvmlDeviceGetMemoryInfo")
	procNvmlDeviceGetTemperature          = modNvml.NewProc("nvmlDeviceGetTemperature")
	procNvmlDeviceGetPowerUsage           = modNvml.NewProc("nvmlDeviceGetPowerUsage")
	procNvmlDeviceGetEnforcedPowerLimit   = modNvml.NewProc("nvmlDeviceGetEnforcedPowerLimit")
	procNvmlDeviceGetPowerManagementLimit = modNvml.NewProc("nvmlDeviceGetPowerManagementLimit")
	procNvmlDeviceGetClockInfo            = modNvml.NewProc("nvmlDeviceGetClockInfo")
	procNvmlDeviceGetFanSpeed             = modNvml.NewProc("nvmlDeviceGetFanSpeed")
	procNvmlDeviceGetPerformanceState     = modNvml.NewProc("nvmlDeviceGetPerformanceState")
)

type nvmlUtilization struct {
	GPU    uint32
	Memory uint32
}

type nvmlMemory struct {
	Total uint64
	Free  uint64
	Used  uint64
}

var (
	nvmlOnce      sync.Once
	nvmlAvailable bool
)

func initNvml() bool {
	nvmlOnce.Do(func() {
		var initProc *windows.LazyProc
		if procNvmlInit_v2.Find() == nil {
			initProc = procNvmlInit_v2
		} else if procNvmlInit.Find() == nil {
			initProc = procNvmlInit
		} else {
			return
		}
		r, _, _ := initProc.Call()
		if r == 0 {
			nvmlAvailable = true
		}
	})
	return nvmlAvailable
}

type LUID struct {
	LowPart  uint32
	HighPart int32
}

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorId              uint32
	DeviceId              uint32
	SubSysId              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           LUID
	Flags                 uint32
}

type pdhFmtCounterValueDouble struct {
	CStatus uint32
	_       uint32
	Double  float64
}

type pdhFmtCounterValueItemW struct {
	SzName   *uint16
	FmtValue pdhFmtCounterValueDouble
}

type gpuPDHQuery struct {
	query    uintptr
	hCounter uintptr
	primedAt time.Time
}

var (
	gpuPDHOnce sync.Once
	gpuPDHInst *gpuPDHQuery
)

func getGpuPDH() *gpuPDHQuery {
	gpuPDHOnce.Do(func() {
		var q uintptr
		if r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
			return
		}
		path, _ := windows.UTF16PtrFromString(`\GPU Engine(*engtype_3D)\Utilization Percentage`)
		var hCounter uintptr
		if r, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&hCounter))); r != 0 {
			_, _, _ = procPdhCloseQuery.Call(q)
			return
		}
		// Prime the counter
		_, _, _ = procPdhCollectQueryData.Call(q)
		gpuPDHInst = &gpuPDHQuery{query: q, hCounter: hCounter, primedAt: time.Now()}
	})
	return gpuPDHInst
}

// collectAllGPUs queries NVIDIA GPUs via direct NVML / nvidia-smi and all other GPUs via
// native DXGI/PDH APIs, running both in parallel and merging the results.
func collectAllGPUs() []GPUSnapshot {
	nvidiaCh := make(chan []GPUSnapshot, 1)
	otherCh := make(chan []GPUSnapshot, 1)
	go func() { nvidiaCh <- queryAllNvidia() }()
	go func() { otherCh <- queryNonNvidiaGPUs() }()
	return append(<-nvidiaCh, <-otherCh...)
}

func queryAllNvidia() []GPUSnapshot {
	if !initNvml() {
		return queryAllNvidiaSmiSubprocess()
	}

	var getCountProc, getHandleProc *windows.LazyProc
	if procNvmlDeviceGetCount_v2.Find() == nil {
		getCountProc = procNvmlDeviceGetCount_v2
	} else if procNvmlDeviceGetCount.Find() == nil {
		getCountProc = procNvmlDeviceGetCount
	} else {
		return nil
	}

	if procNvmlDeviceGetHandleByIndex_v2.Find() == nil {
		getHandleProc = procNvmlDeviceGetHandleByIndex_v2
	} else if procNvmlDeviceGetHandleByIndex.Find() == nil {
		getHandleProc = procNvmlDeviceGetHandleByIndex
	} else {
		return nil
	}

	var count uint32
	r, _, _ := getCountProc.Call(uintptr(unsafe.Pointer(&count)))
	if r != 0 || count == 0 {
		return nil
	}

	snaps := make([]GPUSnapshot, 0, count)
	for i := uint32(0); i < count; i++ {
		var dev uintptr
		r, _, _ := getHandleProc.Call(uintptr(i), uintptr(unsafe.Pointer(&dev)))
		if r != 0 {
			continue
		}

		// NVML_DEVICE_NAME_V2_BUFFER_SIZE.  At 64 a longer name failed with
		// INSUFFICIENT_SIZE, which was ignored, and the GPU showed no name.
		const nvmlNameBufSize = 96
		nameBuf := make([]byte, nvmlNameBufSize)
		if procNvmlDeviceGetName.Find() == nil {
			_, _, _ = procNvmlDeviceGetName.Call(dev, uintptr(unsafe.Pointer(&nameBuf[0])), nvmlNameBufSize)
		}
		name := windows.ByteSliceToString(nameBuf)

		var util nvmlUtilization
		if procNvmlDeviceGetUtilizationRates.Find() == nil {
			_, _, _ = procNvmlDeviceGetUtilizationRates.Call(dev, uintptr(unsafe.Pointer(&util)))
		}

		var mem nvmlMemory
		if procNvmlDeviceGetMemoryInfo.Find() == nil {
			_, _, _ = procNvmlDeviceGetMemoryInfo.Call(dev, uintptr(unsafe.Pointer(&mem)))
		}

		var temp uint32
		if procNvmlDeviceGetTemperature.Find() == nil {
			_, _, _ = procNvmlDeviceGetTemperature.Call(dev, 0, uintptr(unsafe.Pointer(&temp)))
		}

		var power uint32
		if procNvmlDeviceGetPowerUsage.Find() == nil {
			_, _, _ = procNvmlDeviceGetPowerUsage.Call(dev, uintptr(unsafe.Pointer(&power)))
		}

		var powerLimit uint32
		if procNvmlDeviceGetEnforcedPowerLimit.Find() == nil {
			_, _, _ = procNvmlDeviceGetEnforcedPowerLimit.Call(dev, uintptr(unsafe.Pointer(&powerLimit)))
		} else if procNvmlDeviceGetPowerManagementLimit.Find() == nil {
			_, _, _ = procNvmlDeviceGetPowerManagementLimit.Call(dev, uintptr(unsafe.Pointer(&powerLimit)))
		}

		var gfxClock uint32
		if procNvmlDeviceGetClockInfo.Find() == nil {
			_, _, _ = procNvmlDeviceGetClockInfo.Call(dev, 0, uintptr(unsafe.Pointer(&gfxClock)))
		}

		var memClock uint32
		if procNvmlDeviceGetClockInfo.Find() == nil {
			_, _, _ = procNvmlDeviceGetClockInfo.Call(dev, 2, uintptr(unsafe.Pointer(&memClock)))
		}

		// A laptop dGPU is usually driver-controlled and NVML returns
		// NVML_ERROR_NOT_SUPPORTED, which is a different thing from a fan that is
		// stopped — only a non-zero return here means the value is real.
		var fanSpeed uint32
		fanKnown := false
		if procNvmlDeviceGetFanSpeed.Find() == nil {
			if r, _, _ := procNvmlDeviceGetFanSpeed.Call(dev, uintptr(unsafe.Pointer(&fanSpeed))); r == 0 {
				fanKnown = true
			}
		}

		var pState uint32
		pStateStr := ""
		if procNvmlDeviceGetPerformanceState.Find() == nil {
			if r, _, _ := procNvmlDeviceGetPerformanceState.Call(dev, uintptr(unsafe.Pointer(&pState))); r == 0 {
				pStateStr = fmt.Sprintf("P%d", pState)
			}
		}

		snaps = append(snaps, GPUSnapshot{
			Name:        name,
			UtilPct:     float64(util.GPU),
			MemUtilPct:  float64(util.Memory),
			MemUsedMiB:  mem.Used / (1024 * 1024),
			MemTotMiB:   mem.Total / (1024 * 1024),
			TempC:       float64(temp),
			PowerDrawW:  float64(power) / 1000.0,
			PowerLimitW: float64(powerLimit) / 1000.0,
			GfxClockMHz: uint64(gfxClock),
			MemClockMHz: uint64(memClock),
			FanPct:      float64(fanSpeed),
			FanKnown:    fanKnown,
			PState:      pStateStr,
			Source:      GPUSourceNvidiaSmi,
		})
	}
	return snaps
}

// nvidiaSmiPath returns the absolute path of nvidia-smi.exe, or "" if the driver
// did not install one.  It is looked for only where the NVIDIA driver puts it:
// System32 for DCH drivers, NVSMI under Program Files for older ones.  A PATH
// search would run any nvidia-smi.bat or .cmd planted earlier on PATH, through
// cmd.exe, every five seconds.  Resolved once; it also replaces two PATH scans
// per GPU refresh.
var nvidiaSmiPath = sync.OnceValue(func() string {
	var candidates []string
	if sys, err := windows.GetSystemDirectory(); err == nil {
		candidates = append(candidates, filepath.Join(sys, "nvidia-smi.exe"))
	}
	if pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		candidates = append(candidates, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe"))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() {
			return c
		}
	}
	return ""
})

// nvidia-smi query fields — order must match parseNvidiaRow below.
const nvidiaSmiQuery = "name,utilization.gpu,utilization.memory,memory.used,memory.total,temperature.gpu,power.draw,power.limit,clocks.current.graphics,clocks.current.memory,fan.speed,pstate"

// queryAllNvidiaSmiSubprocess runs nvidia-smi once as a fallback.
func queryAllNvidiaSmiSubprocess() []GPUSnapshot {
	exe := nvidiaSmiPath()
	if exe == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe,
		"--query-gpu="+nvidiaSmiQuery,
		"--format=csv,noheader,nounits")
	// Without WaitDelay, Output can block past the timeout when a child of
	// nvidia-smi inherited the stdout pipe.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var snaps []GPUSnapshot
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if s, ok := parseNvidiaRow(line); ok {
			snaps = append(snaps, s)
		}
	}
	return snaps
}

func parseNvidiaRow(line string) (GPUSnapshot, bool) {
	f := strings.Split(line, ", ")
	if len(f) < 12 {
		return GPUSnapshot{}, false
	}
	snap := GPUSnapshot{
		Name:        strings.TrimSpace(f[0]),
		UtilPct:     parseFloat(f[1]),
		MemUtilPct:  parseFloat(f[2]),
		MemUsedMiB:  parseUint(f[3]),
		MemTotMiB:   parseUint(f[4]),
		TempC:       parseFloat(f[5]),
		PowerDrawW:  parseFloat(f[6]),
		PowerLimitW: parseFloat(f[7]),
		GfxClockMHz: parseUint(f[8]),
		MemClockMHz: parseUint(f[9]),
		FanPct:      parseFloat(f[10]),
		FanKnown:    !strings.Contains(strings.ToUpper(f[10]), "N/A"),
		PState:      strings.TrimSpace(f[11]),
		Source:      GPUSourceNvidiaSmi,
	}
	return snap, true
}

func queryNonNvidiaGPUs() []GPUSnapshot {
	excludeNvidia := false
	if initNvml() {
		excludeNvidia = true
	} else if nvidiaSmiPath() != "" {
		excludeNvidia = true
	}

	gpus, err := getDxgiGPUs()
	if err != nil || len(gpus) == 0 {
		return nil
	}

	utils := queryGpuUtils()
	var snaps []GPUSnapshot

	for _, g := range gpus {
		if excludeNvidia && strings.Contains(strings.ToUpper(g.Name), "NVIDIA") {
			continue
		}

		luid := g.PState // We stored the LUID string in PState temporarily
		var util float64
		if utils != nil {
			// The sum over every process's 3D engine overshoots 100 with sampling
			// skew and multi-engine adapters.
			util = min(utils[strings.ToLower(luid)], 100)
		}

		snaps = append(snaps, GPUSnapshot{
			Name:      g.Name,
			UtilPct:   util,
			MemTotMiB: g.MemTotMiB,
			Source:    GPUSourcePowerShell, // Keep as GPUSourcePowerShell so panels render it as fallback GPU
		})
	}

	return snaps
}

func getDxgiGPUs() ([]GPUSnapshot, error) {
	if procCreateDXGIFactory1.Find() != nil {
		return nil, fmt.Errorf("CreateDXGIFactory1 not found")
	}

	var factory unsafe.Pointer
	iidIDXGIFactory1 := windows.GUID{
		Data1: 0x770aae78,
		Data2: 0xf26f,
		Data3: 0x4dba,
		Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87},
	}

	r, _, _ := procCreateDXGIFactory1.Call(
		uintptr(unsafe.Pointer(&iidIDXGIFactory1)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if r != 0 {
		return nil, fmt.Errorf("CreateDXGIFactory1 failed: 0x%x", r)
	}
	defer releaseCOM(factory)

	var gpus []GPUSnapshot
	for i := uintptr(0); ; i++ {
		var adapter unsafe.Pointer
		// IDXGIFactory1::EnumAdapters1 is vtable index 12
		r := callVirtualMethod(factory, 12, i, uintptr(unsafe.Pointer(&adapter)))
		if r != 0 {
			break
		}

		var desc dxgiAdapterDesc1
		// IDXGIAdapter1::GetDesc1 is vtable index 10 (IUnknown: 0-2, IDXGIObject: 3-6, IDXGIAdapter: 7-9, IDXGIAdapter1: 10)
		r = callVirtualMethod(adapter, 10, uintptr(unsafe.Pointer(&desc)))
		if r == 0 {
			// Skip software adapters (DXGI_ADAPTER_FLAG_SOFTWARE = 2)
			if desc.Flags&2 == 0 {
				gpuName := windows.UTF16ToString(desc.Description[:])
				vramBytes := uint64(desc.DedicatedVideoMemory)
				// HighPart is signed; formatting it as such would print a negative LUID
				// that never matches the PDH instance name.
				luidStr := fmt.Sprintf("luid_0x%08x_0x%08x", uint32(desc.AdapterLuid.HighPart), desc.AdapterLuid.LowPart) //nolint:gosec // G115: reinterpreting bits

				gpus = append(gpus, GPUSnapshot{
					Name:      gpuName,
					MemTotMiB: vramBytes / (1024 * 1024),
					PState:    luidStr,
				})
			}
		}
		releaseCOM(adapter)
	}
	return gpus, nil
}

func queryGpuUtils() map[string]float64 {
	pdh := getGpuPDH()
	if pdh == nil {
		return nil
	}

	// A read microseconds after priming yields noise, and the result is cached
	// for gpuTTL.  This runs in the detached cachedSensor refresh, so waiting out
	// the interval costs Collect nothing.
	if wait := pdhMinInterval - time.Since(pdh.primedAt); wait > 0 {
		time.Sleep(wait)
	}

	if r, _, _ := procPdhCollectQueryData.Call(pdh.query); r != 0 {
		return nil
	}

	var bufSize uint32
	var itemCount uint32
	const pdhFmtDouble = 0x00000200

	r, _, _ := procPdhGetFormattedCounterArrayW.Call(
		pdh.hCounter,
		pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		0,
	)
	if r != 0 && r != 0x800007d2 { // PDH_MORE_DATA
		return nil
	}
	if bufSize == 0 {
		return nil
	}

	buffer := make([]byte, bufSize)
	r, _, _ = procPdhGetFormattedCounterArrayW.Call(
		pdh.hCounter,
		pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		uintptr(unsafe.Pointer(&buffer[0])),
	)
	if r != 0 {
		return nil
	}

	utils := make(map[string]float64)
	items := (*[1 << 20]pdhFmtCounterValueItemW)(unsafe.Pointer(&buffer[0]))[:itemCount:itemCount]
	for _, item := range items {
		if item.FmtValue.CStatus == 0 {
			name := strings.ToLower(windows.UTF16PtrToString(item.SzName))
			if idx := strings.Index(name, "luid_"); idx != -1 {
				if len(name) >= idx+26 {
					luid := name[idx : idx+26]
					utils[luid] += item.FmtValue.Double
				}
			}
		}
	}
	return utils
}

// callVirtualMethod calls a COM method through its vtable.  Callers pass Go
// pointers as uintptr (&adapter, &desc), and that conversion only keeps the
// target alive and in place for the call when the callee carries the
// uintptrescapes directive, as LazyProc.Call does.  Without it the stack could move
// under SyscallN and DXGI would write into memory the goroutine had left.
//
//go:uintptrescapes
func callVirtualMethod(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtablePtr := *(*unsafe.Pointer)(obj)
	method := (*[100]uintptr)(vtablePtr)[index]

	callArgs := make([]uintptr, len(args)+1)
	callArgs[0] = uintptr(obj)
	copy(callArgs[1:], args)

	r, _, _ := syscall.SyscallN(method, callArgs...)
	return r
}

func releaseCOM(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	callVirtualMethod(obj, 2)
}

func parseFloat(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return 0
	}
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func parseUint(s string) uint64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return 0
	}
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}
