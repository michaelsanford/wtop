package ui

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
)

// tableKeyMap is the process table's navigation.  Every key reaches the table
// before handleNormalKey sees it, and bubbles' default map binds d (half page
// down), g (top), u, b, f, space and G — so [d] invert and [g] cycle GPU also
// moved the selection.  Only keys the app does not use are bound here.
var tableKeyMap = table.KeyMap{
	LineUp:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑ / k", "move up")),
	LineDown:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓ / j", "move down")),
	PageUp:       key.NewBinding(key.WithKeys("pgup"), key.WithHelp("PgUp", "page up")),
	PageDown:     key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("PgDn", "page down")),
	HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("Ctrl+U", "half page up")),
	HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("Ctrl+D", "half page down")),
	GotoTop:      key.NewBinding(key.WithKeys("home"), key.WithHelp("Home", "first process")),
	GotoBottom:   key.NewBinding(key.WithKeys("end"), key.WithHelp("End", "last process")),
}

// KeyMap defines all keybindings for the application.
type KeyMap struct {
	Up         key.Binding
	Down       key.Binding
	Sort       key.Binding
	SortInvert key.Binding
	CycleGPU   key.Binding
	CycleIO    key.Binding
	Tree       key.Binding
	Kill       key.Binding
	Search     key.Binding
	Help       key.Binding
	Pause      key.Binding
	Confirm    key.Binding
	Cancel     key.Binding
	Quit       key.Binding
}

var defaultKeyMap = KeyMap{
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
		key.WithHelp("↑/k", "up"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
		key.WithHelp("↓/j", "down"),
	),
	Sort: key.NewBinding(
		key.WithKeys("s"),
		key.WithHelp("s", "cycle the sort column"),
	),
	SortInvert: key.NewBinding(
		key.WithKeys("d"),
		key.WithHelp("d", "reverse the sort order"),
	),
	CycleIO: key.NewBinding(
		key.WithKeys("i"),
		key.WithHelp("i", "page GPU / Net / Disk panels"),
	),
	CycleGPU: key.NewBinding(
		key.WithKeys("g"),
		key.WithHelp("g", "next GPU"),
	),
	Tree: key.NewBinding(
		key.WithKeys("t"),
		key.WithHelp("t", "toggle tree view"),
	),
	Kill: key.NewBinding(
		key.WithKeys("x"),
		key.WithHelp("x", "kill the selected process"),
	),
	Search: key.NewBinding(
		key.WithKeys("?"),
		key.WithHelp("?", "search the web for the process"),
	),
	Help: key.NewBinding(
		key.WithKeys("h", "f1"),
		key.WithHelp("h / F1", "this help"),
	),
	// z, as in htop.  A terminal never tells the program a selection is in
	// progress, and Windows Terminal (unlike conhost's "Select" mode) does not
	// block output while one is, so rows re-sorted under the mouse.
	Pause: key.NewBinding(
		key.WithKeys("z"),
		key.WithHelp("z", "pause updates (to select and copy text)"),
	),
	Confirm: key.NewBinding(
		key.WithKeys("y"),
		key.WithHelp("y", "confirm"),
	),
	Cancel: key.NewBinding(
		key.WithKeys("n", "esc"),
		key.WithHelp("n/esc", "cancel"),
	),
	Quit: key.NewBinding(
		key.WithKeys("q", "ctrl+c"),
		key.WithHelp("q / Ctrl+C", "quit"),
	),
}

// helpBindings is every binding the help overlay lists, in display order.  It is
// built from the bindings themselves, so the overlay cannot drift from the keys
// that actually work; TestHelpOverlay_ListsEveryBinding checks the coverage.
func helpBindings(k KeyMap) []key.Binding {
	return []key.Binding{
		tableKeyMap.LineUp, tableKeyMap.LineDown,
		tableKeyMap.PageUp, tableKeyMap.PageDown,
		tableKeyMap.HalfPageUp, tableKeyMap.HalfPageDown,
		tableKeyMap.GotoTop, tableKeyMap.GotoBottom,
		k.Sort, k.SortInvert, k.Tree, k.CycleIO, k.CycleGPU,
		k.Kill, k.Search, k.Pause, k.Help, k.Quit,
	}
}
