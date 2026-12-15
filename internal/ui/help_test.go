package ui

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func sized(w, h int) Model {
	m := New(fixedCollector{viewFixture()})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return updated.(Model)
}

func press(m Model, msg tea.KeyPressMsg) (Model, tea.Cmd) {
	updated, cmd := m.Update(msg)
	return updated.(Model), cmd
}

var ctrlC = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// The overlay is built from the bindings, so it lists every key the status bar
// can drop — including the ones that vanish below 70 and 90 columns.
func TestHelpOverlay_ListsEveryBinding(t *testing.T) {
	m, _ := press(sized(120, 40), runeKey('h'))
	if !m.helping {
		t.Fatal("[h] did not open the help overlay")
	}
	view := stripANSI(m.View().Content)
	for _, b := range helpBindings(m.keys) {
		h := b.Help()
		if h.Key == "" || h.Desc == "" {
			t.Errorf("binding %v has no help text", b.Keys())
			continue
		}
		if !strings.Contains(view, h.Desc) {
			t.Errorf("help overlay is missing %q", h.Desc)
		}
	}
}

func TestHelpOverlay_FitsTerminal(t *testing.T) {
	for _, w := range []int{20, 40, 60, 100, 170} {
		for _, h := range []int{10, 24, 40} {
			m, _ := press(sized(w, h), runeKey('h'))
			view := m.View().Content
			if got := lipgloss.Height(view); got > h {
				t.Errorf("%dx%d: help overlay is %d rows", w, h, got)
			}
			if got := lipgloss.Width(view); got > w {
				t.Errorf("%dx%d: help overlay is %d columns", w, h, got)
			}
		}
	}
}

// Any key closes the overlay, and that key must do nothing else: [j] must not
// also move the selection, [x] must not also open the kill prompt.
func TestHelpOverlay_AnyKeyClosesAndIsConsumed(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{runeKey('j'), runeKey('x'), runeKey('q'), {Code: tea.KeyEscape}} {
		m, _ := press(sized(120, 40), runeKey('h'))
		before := m.tbl.Cursor()
		m, cmd := press(m, k)
		if m.helping {
			t.Errorf("%q did not close the overlay", k.String())
		}
		if m.confirming || m.tbl.Cursor() != before || isQuit(cmd) {
			t.Errorf("%q acted on the app as well as closing the overlay", k.String())
		}
	}
}

// ctrl+c used to do nothing while the kill prompt was open.
func TestCtrlC_QuitsFromOverlays(t *testing.T) {
	m, _ := press(sized(120, 40), runeKey('x'))
	if !m.confirming {
		t.Fatal("[x] did not open the kill prompt")
	}
	if _, cmd := press(m, ctrlC); !isQuit(cmd) {
		t.Error("ctrl+c did not quit from the kill prompt")
	}
	m, _ = press(sized(120, 40), runeKey('h'))
	if _, cmd := press(m, ctrlC); !isQuit(cmd) {
		t.Error("ctrl+c did not quit from the help overlay")
	}
	// [q] on the kill prompt stays a no-op: it sits right next to [n].
	m, _ = press(sized(120, 40), runeKey('x'))
	if m, cmd := press(m, runeKey('q')); isQuit(cmd) || !m.confirming {
		t.Error("[q] on the kill prompt quit or dismissed it")
	}
}

func TestStatusBar_AlwaysOffersHelp(t *testing.T) {
	for _, w := range []int{50, 69, 70, 89, 90, 200} {
		if bar := sized(w, 30).statusBar(); !strings.Contains(bar, "[h] help") {
			t.Errorf("width %d: status bar has no [h] hint: %q", w, bar)
		}
	}
}

// Nothing consumes mouse events, so capturing them only broke the terminal's
// own drag-to-select.
func TestView_DoesNotCaptureMouse(t *testing.T) {
	if mode := sized(120, 40).View().MouseMode; mode != tea.MouseModeNone {
		t.Errorf("MouseMode = %v, want none", mode)
	}
}

func TestKillErrorText(t *testing.T) {
	denied := fmt.Errorf("open process 4: %w", syscall.Errno(5)) // ERROR_ACCESS_DENIED
	other := errors.New("terminate process 9: boom")
	if got := killErrorText(denied); !strings.Contains(got, "elevated") {
		t.Errorf("access denied rendered as %q", got)
	}
	if got := killErrorText(other); got != other.Error() {
		t.Errorf("other error rendered as %q", got)
	}
}

func TestWithInterval_Clamps(t *testing.T) {
	m := New(nil)
	if m.interval != DefaultInterval {
		t.Errorf("default interval %s", m.interval)
	}
	if got := m.WithInterval(time.Millisecond).interval; got != MinInterval {
		t.Errorf("1ms clamped to %s, want %s", got, MinInterval)
	}
	if got := m.WithInterval(3 * time.Second).interval; got != 3*time.Second {
		t.Errorf("3s became %s", got)
	}
}

// [z] freezes the display so a terminal selection survives: a snapshot that
// arrives while paused must change nothing on screen, and resuming must show
// the newest one rather than the stale frame.
func TestPause_FreezesRowsAndResumesWithLatest(t *testing.T) {
	m := sized(120, 40)
	before := m.render()

	m, _ = press(m, runeKey('z'))
	if !m.paused {
		t.Fatal("[z] did not pause")
	}
	frozen := m.render()

	next := viewFixture()
	next.Procs[0].CPUPct = 99 // would re-sort to the top
	next.Procs[0].Name = "jumped-to-the-top.exe"
	updated, _ := m.Update(snapshotMsg{next})
	m = updated.(Model)
	if got := m.render(); got != frozen {
		t.Error("a snapshot changed the screen while paused")
	}
	if strings.Contains(stripANSI(m.render()), "jumped-to-the-top.exe") {
		t.Error("held snapshot leaked into the view")
	}
	if !strings.Contains(stripANSI(m.statusBar()), "PAUSED") {
		t.Errorf("status bar does not say PAUSED: %q", stripANSI(m.statusBar()))
	}
	if frozen == before {
		t.Error("pausing did not mark the status bar")
	}

	m, _ = press(m, runeKey('z'))
	if m.paused || m.held != nil {
		t.Fatal("[z] did not resume")
	}
	if !strings.Contains(stripANSI(m.render()), "jumped-to-the-top.exe") {
		t.Error("resume did not show the snapshot that arrived during the pause")
	}
}

// Collection carries on while paused, so baselines stay fresh.
func TestPause_KeepsCollecting(t *testing.T) {
	m, _ := press(sized(120, 40).WithInterval(MinInterval), runeKey('z'))
	updated, cmd := m.Update(tickMsg{})
	if !updated.(Model).collecting || batchLen(cmd) != 2 {
		t.Error("tick while paused did not collect")
	}
}

func TestStatusBar_PausedNeverExceedsWidth(t *testing.T) {
	for _, w := range []int{20, 40, 50, 69, 70, 90, 100, 120, 200} {
		m, _ := press(sized(w, 30), runeKey('z'))
		if got := lipgloss.Width(m.statusBar()); got > w {
			t.Errorf("width %d: paused status bar is %d cells", w, got)
		}
	}
}
