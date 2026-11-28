//go:build !windows

package collector

import "errors"

// ErrProcessChanged mirrors the Windows sentinel so callers compile everywhere.
var ErrProcessChanged = errors.New("PID now belongs to a different process")

// KillProcess is not supported on non-Windows platforms.
func KillProcess(_ int32, _ int64) error {
	return errors.New("kill not supported on this platform")
}
