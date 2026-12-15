//go:build windows

package collector

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const systemProcessorPerformanceInformation = 8

type systemProcessorPerformanceInformationStruct struct {
	IdleTime       int64
	KernelTime     int64
	UserTime       int64
	DpcTime        int64
	InterruptTime  int64
	InterruptCount uint32
	_              uint32
}

type cpuTracker struct {
	mu        sync.Mutex
	prevCores []systemProcessorPerformanceInformationStruct
	prevTime  time.Time
	buf       []byte
	// cur accumulates every processor group's entries for one sample; reused.
	cur []systemProcessorPerformanceInformationStruct
}

// cpuInfoSize is the size of one per-core entry.  The processor-performance class
// rejects any buffer length that is not a whole number of entries with
// STATUS_INFO_LENGTH_MISMATCH — padding the buffer "for safety" makes every call
// fail — so the buffer is always sized in multiples of this.
const cpuInfoSize = int(unsafe.Sizeof(systemProcessorPerformanceInformationStruct{}))

// maxCPUBufCores bounds the retry loop.  It is far above any real machine and
// keeps the buffer under 200 KB if the kernel ever keeps answering "mismatch".
const maxCPUBufCores = 4096

// maxGroupCores is the most logical processors one Windows processor group
// holds.
const maxGroupCores = 64

var (
	procNtQuerySystemInformationEx   = modNtdll.NewProc("NtQuerySystemInformationEx")
	procGetActiveProcessorGroupCount = modKernel32.NewProc("GetActiveProcessorGroupCount")
)

// The buffer always holds a full group.  Both the legacy and the Ex call answer
// a buffer too small for the group by silently returning fewer entries, not with
// STATUS_INFO_LENGTH_MISMATCH, and runtime.NumCPU follows the process affinity
// mask — so sizing from it undercounted the cores of an affinity-restricted wtop.
var globalCPUTracker = &cpuTracker{
	buf: make([]byte, maxGroupCores*cpuInfoSize),
}

func collectCPUNative() (CPUSnapshot, error) {
	return globalCPUTracker.collect()
}

// activeGroups returns how many processor groups to query, or 0 when the
// group-aware API is unavailable and the legacy single-group call must be used.
func activeGroups() int {
	if procNtQuerySystemInformationEx.Find() != nil || procGetActiveProcessorGroupCount.Find() != nil {
		return 0
	}
	n, _, _ := procGetActiveProcessorGroupCount.Call()
	return int(n)
}

// queryGroup fills ct.buf with one processor group's entries and returns how
// many there are.  group < 0 selects the legacy call, which answers for the
// calling thread's group only.
//
// On a machine with more than 64 logical processors, SystemProcessorPerformance-
// Information through plain NtQuerySystemInformation reports just one group, so
// the CPU panel silently showed a fraction of the machine.  The Ex variant takes
// the group number as its input buffer.
func (ct *cpuTracker) queryGroup(group int) (int, error) {
	for {
		var returnLength uint32
		var r uintptr
		if group < 0 {
			r, _, _ = procNtQuerySystemInformation.Call(
				uintptr(systemProcessorPerformanceInformation),
				uintptr(unsafe.Pointer(&ct.buf[0])),
				uintptr(len(ct.buf)),
				uintptr(unsafe.Pointer(&returnLength)),
			)
		} else {
			g := uint16(group) //nolint:gosec // G115: group count is a WORD
			r, _, _ = procNtQuerySystemInformationEx.Call(
				uintptr(systemProcessorPerformanceInformation),
				uintptr(unsafe.Pointer(&g)),
				unsafe.Sizeof(g),
				uintptr(unsafe.Pointer(&ct.buf[0])),
				uintptr(len(ct.buf)),
				uintptr(unsafe.Pointer(&returnLength)),
			)
		}
		if r == 0 {
			return int(returnLength) / cpuInfoSize, nil
		}
		if r != uintptr(statusInfoLengthMismatch) {
			return 0, syscall.Errno(r)
		}
		// Trust the kernel's size when it is a whole number of entries;
		// otherwise double the entry count.  Either way stay on a multiple of
		// cpuInfoSize, or the next call fails the same way.
		newSize := 2 * len(ct.buf)
		if rl := int(returnLength); rl > len(ct.buf) && rl%cpuInfoSize == 0 {
			newSize = rl
		}
		newSize = (newSize + cpuInfoSize - 1) / cpuInfoSize * cpuInfoSize
		if newSize > maxCPUBufCores*cpuInfoSize {
			return 0, syscall.Errno(r)
		}
		ct.buf = make([]byte, newSize)
	}
}

func (ct *cpuTracker) collect() (CPUSnapshot, error) {
	ct.mu.Lock()
	defer ct.mu.Unlock()

	// One pass per processor group; without the group-aware API, a single pass
	// of the legacy call (group -1).
	groups := activeGroups()
	legacy := groups == 0
	if legacy {
		groups = 1
	}

	ct.cur = ct.cur[:0]
	for g := range groups {
		if legacy {
			g = -1
		}
		n, err := ct.queryGroup(g)
		if err != nil {
			return CPUSnapshot{}, err
		}
		ct.cur = append(ct.cur, unsafe.Slice((*systemProcessorPerformanceInformationStruct)(unsafe.Pointer(&ct.buf[0])), n)...)
	}
	numCores := len(ct.cur)
	if numCores == 0 {
		return CPUSnapshot{}, nil
	}

	curCores := ct.cur
	now := time.Now()

	corePcts := make([]float64, numCores)
	totalBusyPct := 0.0

	if len(ct.prevCores) == numCores && !ct.prevTime.IsZero() {
		for i := 0; i < numCores; i++ {
			cur := &curCores[i]
			prev := &ct.prevCores[i]

			deltaKernel := cur.KernelTime - prev.KernelTime
			deltaUser := cur.UserTime - prev.UserTime
			deltaIdle := cur.IdleTime - prev.IdleTime

			deltaTotal := deltaKernel + deltaUser
			deltaBusy := deltaTotal - deltaIdle

			if deltaTotal > 0 && deltaBusy > 0 {
				pct := (float64(deltaBusy) / float64(deltaTotal)) * 100.0
				if pct > 100.0 {
					pct = 100.0
				}
				corePcts[i] = pct
			}
			totalBusyPct += corePcts[i]
		}
	}

	// Update previous state
	if len(ct.prevCores) != numCores {
		ct.prevCores = make([]systemProcessorPerformanceInformationStruct, numCores)
	}
	copy(ct.prevCores, curCores)
	ct.prevTime = now

	aggrPct := 0.0
	if numCores > 0 {
		aggrPct = totalBusyPct / float64(numCores)
	}

	snap := CPUSnapshot{
		CorePcts: corePcts,
		AggrPct:  aggrPct,
	}
	augmentCPUClock(&snap)
	return snap, nil
}
