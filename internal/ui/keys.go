package ui

import (
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/table"
)

// tableKeyMap is the process table's navigation.  Every key reaches the table
// before handleNormalKey sees it, and bubbles' default map binds d (half page
// down), g (top), u, b, f, space and G — so [d] invert and [g] cycle GPU also
// moved the selection.  Only keys the app does not use are bound here.
var tableKeyMap = table.KeyMap{
	LineUp:       key.NewBinding(key.WithKeys("up", "k")),
	LineDown:     key.NewBinding(key.WithKeys("down", "j")),
	PageUp:       key.NewBinding(key.WithKeys("pgup")),
	PageDown:     key.NewBinding(key.WithKeys("pgdown")),
	HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u")),
	HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d")),
	GotoTop:      key.NewBinding(key.WithKeys("home")),
	GotoBottom:   key.NewBinding(key.WithKeys("end")),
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
		key.WithHelp("s", "cycle sort"),
	),
	SortInvert: key.NewBinding(
		key.WithKeys("d"),
		key.WithHelp("d", "invert sort"),
	),
	CycleIO: key.NewBinding(
		key.WithKeys("i"),
		key.WithHelp("i", "cycle I/O panel"),
	),
	CycleGPU: key.NewBinding(
		key.WithKeys("g"),
		key.WithHelp("g", "cycle GPU"),
	),
	Tree: key.NewBinding(
		key.WithKeys("t"),
		key.WithHelp("t", "tree view"),
	),
	Kill: key.NewBinding(
		key.WithKeys("x"),
		key.WithHelp("x", "kill process"),
	),
	Search: key.NewBinding(
		key.WithKeys("?"),
		key.WithHelp("?", "search web"),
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
		key.WithHelp("q", "quit"),
	),
}
