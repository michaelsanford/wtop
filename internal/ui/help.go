package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// renderHelpOverlay draws the key reference full screen, the same way the kill
// confirmation is drawn.  It exists because the status bar cannot hold every
// hint: below 90 columns [d] [i] [?] [g] drop out of it, and below 70 so does
// [t], so on a narrow terminal there was no way to discover them.
//
// Rows wider than the terminal are clipped rather than wrapped: a wrapped row
// would make the overlay taller than the terminal.
func renderHelpOverlay(k KeyMap, termW, termH int) string {
	bindings := helpBindings(k)

	keyW := 0
	for _, b := range bindings {
		keyW = max(keyW, lipgloss.Width(b.Help().Key))
	}

	var body strings.Builder
	body.WriteString(styleConfirmTitle.Render("wtop keys"))
	body.WriteString("\n")
	for _, b := range bindings {
		h := b.Help()
		body.WriteString("\n")
		body.WriteString(styleHelpKey.Render(padRight(h.Key, keyW)))
		body.WriteString("  ")
		body.WriteString(h.Desc)
	}
	body.WriteString("\n\n")
	body.WriteString(styleMuted.Render("any key closes this"))

	box := styleConfirmBox.Render(body.String())
	// The box's own chrome (border and padding) is what overflows a tiny
	// terminal; clip each line rather than let Place wrap it.
	if termW > 0 && lipgloss.Width(box) > termW {
		lines := strings.Split(box, "\n")
		for i, l := range lines {
			lines[i] = ansi.Truncate(l, termW, "")
		}
		box = strings.Join(lines, "\n")
	}
	if termH > 0 && lipgloss.Height(box) > termH {
		box = strings.Join(strings.Split(box, "\n")[:termH], "\n")
	}
	return lipgloss.Place(termW, termH, lipgloss.Center, lipgloss.Center, box)
}

// padRight pads s with spaces to w display cells.
func padRight(s string, w int) string {
	if n := lipgloss.Width(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}
