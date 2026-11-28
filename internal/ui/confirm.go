package ui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

type confirmState struct {
	pid  int32
	name string
	// createTime pins the confirmation to the process that was selected; see
	// collector.KillProcess.
	createTime int64
	// hostsWtop is set for wtop's own ancestry: the shell and terminal it runs in.
	hostsWtop bool
}

func renderConfirmOverlay(s confirmState, termW, termH int) string {
	target := styleMuted.Render(fmt.Sprintf("%s (PID %d)", s.name, s.pid))
	if s.hostsWtop {
		target += "\n" + styleConfirmTitle.Render("This hosts wtop: killing it closes this terminal.")
	}
	body := fmt.Sprintf(
		"%s\n%s\n\n%s",
		styleConfirmTitle.Render("Kill process?"),
		target,
		"[y] confirm   [n / Esc] cancel",
	)
	box := styleConfirmBox.Render(body)
	return lipgloss.Place(termW, termH, lipgloss.Center, lipgloss.Center, box)
}
