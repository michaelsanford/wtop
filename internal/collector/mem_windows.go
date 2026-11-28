//go:build windows

package collector

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")

	modPdh                          = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQuery                = modPdh.NewProc("PdhOpenQuery")
	procPdhAddEnglishCounterW       = modPdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData         = modPdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterValue = modPdh.NewProc("PdhGetFormattedCounterValue")
	procPdhCloseQuery               = modPdh.NewProc("PdhCloseQuery")
)

// memoryStatusEx mirrors MEMORYSTATUSEX from kernel32.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

const pdhFmtLarge = 0x00000400

// pdhFmtCounterValue mirrors PDH_FMT_COUNTERVALUE for the LARGE (int64) union member.
type pdhFmtCounterValue struct {
	CStatus uint32
	_       uint32 // alignment padding to match the C union
	Large   int64
}

type memPDHQuery struct {
	query uintptr
	hMod  uintptr
	// The standby list is split by priority into three counters; together they
	// are what Task Manager calls Standby.  (\Memory\Cache Bytes, used before,
	// is the system cache working set — memory in use, not standby.)
	hStandby [3]uintptr
	hFree    uintptr
}

var (
	memPDHOnce sync.Once
	memPDHInst *memPDHQuery
)

func getMemPDH() *memPDHQuery {
	memPDHOnce.Do(func() {
		var q uintptr
		if r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
			return
		}
		m := &memPDHQuery{query: q}

		add := func(path string) uintptr {
			p, _ := windows.UTF16PtrFromString(path)
			var h uintptr
			_, _, _ = procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&h)))
			return h
		}
		m.hMod = add(`\Memory\Modified Page List Bytes`)
		m.hStandby = [3]uintptr{
			add(`\Memory\Standby Cache Reserve Bytes`),
			add(`\Memory\Standby Cache Normal Priority Bytes`),
			add(`\Memory\Standby Cache Core Bytes`),
		}
		m.hFree = add(`\Memory\Free & Zero Page List Bytes`)
		memPDHInst = m
	})
	return memPDHInst
}

func collectMemNative() (MemSnapshot, error) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r == 0 {
		return MemSnapshot{}, syscall.GetLastError()
	}

	used := ms.TotalPhys - ms.AvailPhys
	ramPct := 0.0
	if ms.TotalPhys > 0 {
		ramPct = float64(used) / float64(ms.TotalPhys) * 100.0
	}

	// MEMORYSTATUSEX's "page file" fields are the commit charge and commit limit
	// (RAM plus every pagefile), not the pagefile.  They used to fill Swap too,
	// which showed gigabytes of "swap" on a machine with no pagefile at all.
	snap := MemSnapshot{
		RAMUsedBytes:     used,
		RAMTotalBytes:    ms.TotalPhys,
		RAMPct:           ramPct,
		CommitLimitBytes: ms.TotalPageFile,
		CommittedBytes:   ms.TotalPageFile - ms.AvailPageFile,
	}
	if total, inUse, ok := pageFileUsage(); ok {
		snap.SwapTotalBytes = total
		snap.SwapUsedBytes = inUse
		if total > 0 {
			snap.SwapPct = float64(inUse) / float64(total) * 100.0
		}
	}

	// Memory composition via persistent PDH counters
	pdh := getMemPDH()
	if pdh != nil {
		if r, _, _ := procPdhCollectQueryData.Call(pdh.query); r == 0 {
			readLarge := func(h uintptr) uint64 {
				var v pdhFmtCounterValue
				r, _, _ := procPdhGetFormattedCounterValue.Call(h, pdhFmtLarge, 0, uintptr(unsafe.Pointer(&v)))
				if r != 0 || v.CStatus != 0 || v.Large < 0 {
					return 0
				}
				return uint64(v.Large)
			}
			snap.ModifiedBytes = readLarge(pdh.hMod)
			for _, h := range pdh.hStandby {
				snap.StandbyBytes += readLarge(h)
			}
			snap.FreeBytes = readLarge(pdh.hFree)
			snap.RAMCachedBytes = snap.StandbyBytes
		}
	}

	return snap, nil
}

func augmentMemSnapshot(s *MemSnapshot) {
	// Preserved for fallback compatibility
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r != 0 {
		s.CommitLimitBytes = ms.TotalPageFile
		s.CommittedBytes = ms.TotalPageFile - ms.AvailPageFile
	}

	pdh := getMemPDH()
	if pdh == nil {
		return
	}
	if r, _, _ := procPdhCollectQueryData.Call(pdh.query); r != 0 {
		return
	}

	readLarge := func(h uintptr) uint64 {
		var v pdhFmtCounterValue
		r, _, _ := procPdhGetFormattedCounterValue.Call(h, pdhFmtLarge, 0, uintptr(unsafe.Pointer(&v)))
		if r != 0 || v.CStatus != 0 || v.Large < 0 {
			return 0
		}
		return uint64(v.Large)
	}

	s.ModifiedBytes = readLarge(pdh.hMod)
	for _, h := range pdh.hStandby {
		s.StandbyBytes += readLarge(h)
	}
	s.FreeBytes = readLarge(pdh.hFree)
}

// systemPageFileInformation is the SYSTEM_INFORMATION_CLASS for pagefile usage.
const systemPageFileInformation = 18

// pageFileUsage returns the size and usage of all pagefiles in bytes.  One
// NtQuerySystemInformation call; no pagefile is a valid answer of 0/0.
func pageFileUsage() (total, inUse uint64, ok bool) {
	// []uint64 for 8-byte alignment.  4 KiB holds dozens of records; grow only
	// if the kernel says otherwise.
	buf := make([]uint64, 512)
	for range 4 {
		var n uint32
		r, _, _ := procNtQuerySystemInformation.Call(
			systemPageFileInformation,
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)*8),
			uintptr(unsafe.Pointer(&n)),
		)
		if r == uintptr(statusInfoLengthMismatch) {
			buf = make([]uint64, len(buf)*4)
			continue
		}
		if r != 0 {
			return 0, 0, false
		}
		bytes := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), min(int(n), len(buf)*8))
		totalPages, usedPages := parsePageFiles(bytes)
		page := uint64(windows.Getpagesize()) //nolint:gosec // G115: page size is positive
		return totalPages * page, usedPages * page, true
	}
	return 0, 0, false
}
