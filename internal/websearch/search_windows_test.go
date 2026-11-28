//go:build windows

package websearch

import (
	"testing"

	"golang.org/x/sys/windows"
)

// A browser started from a below-normal wtop inherited below-normal priority for
// its whole session.  normalPriority must lift the class for the launch and put
// it back afterwards.
func TestNormalPriority_LiftsAndRestoresBelowNormal(t *testing.T) {
	self := windows.CurrentProcess()
	orig, err := windows.GetPriorityClass(self)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.SetPriorityClass(self, orig) })

	if err := windows.SetPriorityClass(self, windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
		t.Fatal(err)
	}
	restore := normalPriority()
	if got, _ := windows.GetPriorityClass(self); got != windows.NORMAL_PRIORITY_CLASS {
		t.Errorf("during launch: priority class %#x, want NORMAL", got)
	}
	restore()
	if got, _ := windows.GetPriorityClass(self); got != windows.BELOW_NORMAL_PRIORITY_CLASS {
		t.Errorf("after launch: priority class %#x, want BELOW_NORMAL restored", got)
	}
}
