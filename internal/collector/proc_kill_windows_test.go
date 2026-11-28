//go:build windows

package collector

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func startSleeper(t *testing.T) *exec.Cmd {
	t.Helper()
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(sys, "PING.EXE"), "-n", "60", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func createTimeOf(t *testing.T, pid int) int64 {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		t.Fatal(err)
	}
	return filetimeToInt64(c)
}

// A PID whose creation time no longer matches is a recycled PID: refuse it and
// leave the process running.
func TestKillProcess_RefusesAMismatchedCreateTime(t *testing.T) {
	cmd := startSleeper(t)
	pid := int32(cmd.Process.Pid) //nolint:gosec // G115: Windows PIDs fit in int32
	ct := createTimeOf(t, cmd.Process.Pid)

	if err := KillProcess(pid, ct+1); !errors.Is(err, ErrProcessChanged) {
		t.Fatalf("KillProcess with a stale create time = %v, want ErrProcessChanged", err)
	}
	if createTimeOf(t, cmd.Process.Pid) != ct {
		t.Fatal("process was disturbed by a refused kill")
	}

	if err := KillProcess(pid, ct); err != nil {
		t.Fatalf("KillProcess with the right create time: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Error("process exited cleanly; expected it to have been terminated")
	}
}

func TestKillProcess_RefusesSelf(t *testing.T) {
	if err := KillProcess(int32(os.Getpid()), 0); err == nil { //nolint:gosec // G115
		t.Fatal("KillProcess accepted wtop's own PID")
	}
}

// The native snapshot must carry the same creation time GetProcessTimes reports,
// or every kill from the UI would be refused.
func TestCollectProcsNative_CarriesCreateTime(t *testing.T) {
	cmd := startSleeper(t)
	want := createTimeOf(t, cmd.Process.Pid)
	procs, err := collectProcsNative()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if int(p.PID) == cmd.Process.Pid {
			if p.CreateTime != want {
				t.Fatalf("snapshot CreateTime = %d, GetProcessTimes = %d", p.CreateTime, want)
			}
			return
		}
	}
	t.Fatal("spawned process missing from the snapshot")
}
