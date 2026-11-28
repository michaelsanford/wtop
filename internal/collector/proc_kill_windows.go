//go:build windows

package collector

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// ErrProcessChanged means the PID no longer names the process that was selected:
// it exited and Windows handed the number to something else.
var ErrProcessChanged = errors.New("PID now belongs to a different process")

// KillProcess forcefully terminates the process with this PID, but only if it is
// still the one that was created at createTime (a FILETIME, as carried by
// ProcSnapshot.CreateTime).  Windows reuses PIDs quickly, and the kill is
// confirmed seconds after the process was selected, so the PID alone can name a
// different process by then.  A zero createTime skips the check.
//
// wtop's own PID is refused: TerminateProcess on ourselves skips Bubble Tea's
// teardown and leaves the terminal in raw mode on the alternate screen.
func KillProcess(pid int32, createTime int64) error {
	if pid <= 0 {
		return fmt.Errorf("invalid PID %d", pid)
	}
	if int(pid) == os.Getpid() {
		return errors.New("refusing to kill wtop itself; press q to quit")
	}
	handle, err := windows.OpenProcess(
		windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle) //nolint:errcheck

	if createTime != 0 {
		var created, exited, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
			return fmt.Errorf("query process %d: %w", pid, err)
		}
		if filetimeToInt64(created) != createTime {
			return fmt.Errorf("kill %d: %w", pid, ErrProcessChanged)
		}
	}

	if err := windows.TerminateProcess(handle, 1); err != nil {
		return fmt.Errorf("terminate process %d: %w", pid, err)
	}
	return nil
}

func filetimeToInt64(ft windows.Filetime) int64 {
	return int64(ft.HighDateTime)<<32 | int64(ft.LowDateTime)
}
