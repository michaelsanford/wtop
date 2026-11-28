package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func runeKey(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

// Every key reaches the table before the app's own handler, so an app key the
// table also binds silently moves the selection — [d] and [g] used to.
func TestAppKeys_DoNotMoveTheCursor(t *testing.T) {
	for _, r := range []rune{'s', 'd', 'g', 'i', 't'} {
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

// No table binding may shadow an app binding.
func TestTableKeyMap_DisjointFromAppKeys(t *testing.T) {
	app := []key.Binding{
		defaultKeyMap.Sort, defaultKeyMap.SortInvert, defaultKeyMap.CycleGPU,
		defaultKeyMap.CycleIO, defaultKeyMap.Tree, defaultKeyMap.Kill,
		defaultKeyMap.Search, defaultKeyMap.Confirm, defaultKeyMap.Cancel, defaultKeyMap.Quit,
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
