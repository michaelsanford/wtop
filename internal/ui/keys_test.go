package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/michaelsanford/wtop/internal/collector"
)

func runeKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// Every key reaches the table before the app's own handler, so an app key the
// table also binds silently moves the selection — [d] and [g] used to.
func TestAppKeys_DoNotMoveTheCursor(t *testing.T) {
	for _, r := range []rune{'s', 'd', 'g', 'i', 't', 'h', 'z'} {
		m := New(fixedCollector{viewFixture()})
		updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		mm := updated.(Model)
		mm.tbl.SetCursor(3)
		before, _, _ := mm.selectedRow()
		if r == 'd' || r == 's' || r == 't' {
			// These re-sort or re-shape the rows, so compare the cursor index
			// rather than the PID under it.
			updated, _ = mm.Update(runeKey(r))
			if got := updated.(Model).tbl.Cursor(); got != 3 {
				t.Errorf("[%c] moved the cursor from row 3 to %d", r, got)
			}
			continue
		}
		updated, _ = mm.Update(runeKey(r))
		if pid, _, _ := updated.(Model).selectedRow(); pid != before {
			t.Errorf("[%c] moved the selection from PID %d to %d", r, before, pid)
		}
	}
}

// The selection belongs to a process, not a row: when a new snapshot re-sorts
// the list, the cursor must follow the PID it was on.
func TestSelection_FollowsPIDAcrossResort(t *testing.T) {
	snap := viewFixture()
	m := New(fixedCollector{snap})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	mm := updated.(Model)
	mm.tbl.MoveDown(5)
	pid, _, ok := mm.selectedRow()
	if !ok {
		t.Fatal("no selection")
	}

	// Push the selected process to the top of the CPU ranking.
	next := snap
	next.Procs = slices.Clone(snap.Procs)
	for i := range next.Procs {
		if next.Procs[i].PID == pid {
			next.Procs[i].CPUPct = 99
		}
	}
	updated, _ = mm.Update(snapshotMsg{next})
	after := updated.(Model)
	if got, _, _ := after.selectedRow(); got != pid {
		t.Errorf("selection moved from PID %d to %d after a re-sort", pid, got)
	}
	if !strings.Contains(after.View().Content, "99.0") {
		t.Error("selected row is not on screen after following it")
	}
}

// A confirmation left open while its process exits — or its PID is recycled —
// must close rather than stay aimed at the number.
func TestKillConfirm_ClosesWhenTheProcessChanges(t *testing.T) {
	snap := viewFixture()
	for i := range snap.Procs {
		snap.Procs[i].CreateTime = 1000
	}
	m := New(fixedCollector{snap})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	updated, _ = updated.(Model).Update(runeKey('x'))
	mm := updated.(Model)
	if !mm.confirming || mm.confirm.createTime != 1000 {
		t.Fatalf("confirm not opened with the create time: %+v", mm.confirm)
	}

	// Same snapshot again: the overlay stays.
	updated, _ = mm.Update(snapshotMsg{snap})
	if !updated.(Model).confirming {
		t.Fatal("confirm closed although the process is unchanged")
	}

	// Same PID, new process.
	next := snap
	next.Procs = slices.Clone(snap.Procs)
	for i := range next.Procs {
		if next.Procs[i].PID == mm.confirm.pid {
			next.Procs[i].CreateTime = 2000
		}
	}
	updated, _ = mm.Update(snapshotMsg{next})
	if updated.(Model).confirming {
		t.Error("confirm stayed open on a recycled PID")
	}
}

// A failed kill must be visible, and must outlive the next snapshot.
func TestKillResult_ErrorIsShownUntilItExpires(t *testing.T) {
	snap := viewFixture()
	m := New(fixedCollector{snap})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	updated, _ = updated.(Model).Update(killResultMsg{pid: 7, err: errors.New("Access is denied.")})
	updated, _ = updated.(Model).Update(snapshotMsg{snap})
	mm := updated.(Model)
	if !strings.Contains(mm.statusBar(), "Access is denied.") {
		t.Fatalf("kill error not in status bar after a snapshot: %q", mm.statusBar())
	}
	for range flashDuration {
		updated, _ = mm.Update(tickMsg{})
		mm = updated.(Model)
	}
	if strings.Contains(mm.statusBar(), "Access is denied.") {
		t.Error("kill error still shown after it should have expired")
	}
}

// In tree view the Name cell carries connectors and the self marker; the
// overlay must name the process, not the cell.
func TestKillConfirm_NamesTheProcessNotTheTreeCell(t *testing.T) {
	snap := collector.Snapshot{Procs: []collector.ProcSnapshot{
		{PID: 1, Name: "WindowsTerminal.exe", Self: true},
		{PID: 2, PPID: 1, Name: "pwsh.exe", Self: true},
	}}
	m := New(fixedCollector{snap})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	updated, _ = updated.(Model).Update(runeKey('t'))
	mm := updated.(Model)
	mm.tbl.MoveDown(1)
	updated, _ = mm.Update(runeKey('x'))
	c := updated.(Model).confirm
	if c.name != "pwsh.exe" || c.pid != 2 {
		t.Errorf("overlay names %q (PID %d), want pwsh.exe (PID 2)", c.name, c.pid)
	}
	if !c.hostsWtop {
		t.Error("overlay does not warn that the process hosts wtop")
	}
}

// No table binding may shadow an app binding.
func TestTableKeyMap_DisjointFromAppKeys(t *testing.T) {
	app := []key.Binding{
		defaultKeyMap.Sort, defaultKeyMap.SortInvert, defaultKeyMap.CycleGPU,
		defaultKeyMap.CycleIO, defaultKeyMap.Tree, defaultKeyMap.Kill,
		defaultKeyMap.Search, defaultKeyMap.Help, defaultKeyMap.Pause, defaultKeyMap.Confirm, defaultKeyMap.Cancel, defaultKeyMap.Quit,
	}
	tbl := []key.Binding{
		tableKeyMap.LineUp, tableKeyMap.LineDown, tableKeyMap.PageUp, tableKeyMap.PageDown,
		tableKeyMap.HalfPageUp, tableKeyMap.HalfPageDown, tableKeyMap.GotoTop, tableKeyMap.GotoBottom,
	}
	used := map[string]bool{}
	for _, b := range app {
		for _, k := range b.Keys() {
			used[k] = true
		}
	}
	for _, b := range tbl {
		for _, k := range b.Keys() {
			if used[k] {
				t.Errorf("table binding %q collides with an app key", k)
			}
		}
	}
}
