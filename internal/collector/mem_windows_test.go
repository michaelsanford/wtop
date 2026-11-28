//go:build windows

package collector

import "testing"

// Swap is the pagefile, which is always smaller than the commit limit (RAM plus
// every pagefile).  Before the fix the two were the same number.
func TestCollectMemNative_SwapIsThePagefileNotCommit(t *testing.T) {
	s, err := collectMemNative()
	if err != nil {
		t.Fatal(err)
	}
	if s.SwapTotalBytes >= s.CommitLimitBytes {
		t.Errorf("swap total %d >= commit limit %d: swap is still commit charge", s.SwapTotalBytes, s.CommitLimitBytes)
	}
	if s.SwapUsedBytes > s.SwapTotalBytes {
		t.Errorf("swap used %d > total %d", s.SwapUsedBytes, s.SwapTotalBytes)
	}
	t.Logf("pagefile %d/%d MiB, commit %d/%d MiB",
		s.SwapUsedBytes>>20, s.SwapTotalBytes>>20, s.CommittedBytes>>20, s.CommitLimitBytes>>20)
}
