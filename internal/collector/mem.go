package collector

import (
	"encoding/binary"
	"github.com/shirou/gopsutil/v4/mem"
)

func collectMem() (MemSnapshot, error) {
	return collectMemNative()
}

func collectMemFallback() (MemSnapshot, error) {
	vm, err := mem.VirtualMemory()
	if err != nil {
		return MemSnapshot{}, err
	}

	sw, err := mem.SwapMemory()
	if err != nil {
		sw = &mem.SwapMemoryStat{}
	}

	snap := MemSnapshot{
		RAMUsedBytes:    vm.Used,
		RAMTotalBytes:   vm.Total,
		RAMPct:          vm.UsedPercent,
		RAMCachedBytes:  vm.Cached,
		RAMBuffersBytes: vm.Buffers,
		SwapUsedBytes:   sw.Used,
		SwapTotalBytes:  sw.Total,
		SwapPct:         sw.UsedPercent,
	}
	augmentMemSnapshot(&snap)
	return snap, nil
}

// parsePageFiles sums the SYSTEM_PAGEFILE_INFORMATION records that
// NtQuerySystemInformation(SystemPageFileInformation) returns.  Each record
// begins NextEntryOffset, TotalSize, TotalInUse (ULONGs, sizes in pages); the
// name that follows is not needed.  It reads with encoding/binary rather than a
// struct overlay so it stays portable and testable, and it stops on any offset
// that would leave the buffer instead of trusting it.
func parsePageFiles(buf []byte) (totalPages, usedPages uint64) {
	for off := 0; off+12 <= len(buf); {
		next := binary.LittleEndian.Uint32(buf[off:])
		totalPages += uint64(binary.LittleEndian.Uint32(buf[off+4:]))
		usedPages += uint64(binary.LittleEndian.Uint32(buf[off+8:]))
		if next == 0 {
			break
		}
		off += int(next)
	}
	return totalPages, usedPages
}
