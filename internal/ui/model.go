package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/michaelsanford/wtop/internal/collector"
	"github.com/michaelsanford/wtop/internal/ui/panels"
	"github.com/michaelsanford/wtop/internal/version"
	"github.com/michaelsanford/wtop/internal/websearch"
)

// stripANSI removes the SGR/CSI sequences lipgloss and bubbles/table emit.  It
// ends a sequence at the first letter, so it is not a general-purpose stripper
// (an OSC sequence would leak its tail) — but nothing reaching it carries one:
// lipgloss emits only CSI, and names are cleaned of control characters at the
// collector.  ansi.Strip was measured as a replacement and cost 2.5x the
// allocations in extendSelectedRow, which strips every visible line.
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inEscape := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inEscape {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				inEscape = false
			}
			continue
		}
		if c == 0x1b {
			inEscape = true
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// Layout: CPU full-width on top; Mem + GPU side-by-side below; process table.
const (
	metricsPanelInnerH = 9 // inner content lines for the Mem / GPU row (NVIDIA fills all 9)
	statusBarH         = 1
)

// sortDefaultAsc controls the initial sort direction when cycling to each field.
var sortDefaultAsc = [sortFieldCount]bool{
	SortByCPU:   false, // highest CPU first
	SortByMem:   false, // highest mem first
	SortByPID:   true,  // lowest PID first
	SortByName:  true,  // A-Z
	SortByDiskR: false, // busiest reader first
	SortByDiskW: false, // busiest writer first
}

// SortField controls the process list sort order.
type SortField int

const (
	SortByCPU SortField = iota
	SortByMem
	SortByPID
	SortByName
	SortByDiskR
	SortByDiskW
	sortFieldCount
)

var sortLabels = [...]string{"CPU%", "MEM", "PID", "Name", "DISK R", "DISK W"}

// Messages exchanged within the Bubble Tea update loop.
type tickMsg time.Time

type snapshotMsg struct{ s collector.Snapshot }

type killResultMsg struct {
	pid int32
	err error
}

type searchResultMsg struct{ err error }

// Model is the root Bubble Tea model.
type Model struct {
	snap collector.Snapshot
	// collecting is set while a Collect is in flight.  The tick fires every
	// second regardless, and wtop runs below normal priority, so under load —
	// exactly when it is being watched — a collect can outlast the interval.
	// Overlapping collects take their CPU and I/O baselines microseconds apart,
	// which reads as spikes, and can deliver snapshots out of order.  A tick that
	// finds one in flight is skipped instead.
	collecting bool
	// flash is the outcome of a user action (kill, search), shown in the status
	// bar for flashTicks ticks.  It is kept apart from the per-tick degraded
	// indicator so an action's outcome stays on screen long enough to read.
	flash      string
	flashTicks int
	sortBy     SortField
	rotIdx     rotationSlot
	sortAsc    bool
	gpuIdx     int
	treeView   bool
	tbl        table.Model
	width      int
	height     int
	tableH     int
	hostname   string

	confirming bool
	confirm    confirmState

	// searching is set while a [?] launch is in flight.  Holding the key
	// auto-repeats it, and each repeat used to open another browser tab.
	searching bool

	// helping is set while the key reference overlay is shown.
	helping bool

	// paused freezes the display so text can be selected and copied: snapshots
	// keep arriving — so CPU and I/O baselines stay current and resuming shows
	// live numbers, not an average over the pause — but the newest is parked in
	// held instead of being shown.
	paused bool
	held   *collector.Snapshot

	// interval is the refresh period; see WithInterval.
	interval time.Duration

	coll collector.Collector
	keys KeyMap
}

// New returns an initialised Model with an initial snapshot pre-populated for instant display.
func New(coll collector.Collector) Model {
	host, _ := os.Hostname()
	initAsc := sortDefaultAsc[SortByCPU]
	tbl := table.New(
		table.WithColumns(panels.BuildColumns(120, panels.SortColFor(int(SortByCPU)), initAsc)),
		table.WithFocused(true),
		table.WithHeight(10),
		table.WithKeyMap(tableKeyMap),
	)
	tbl.SetStyles(panels.TableStyles())

	m := Model{
		coll:     coll,
		keys:     defaultKeyMap,
		hostname: host,
		tbl:      tbl,
		tableH:   10,
		sortAsc:  initAsc,
		interval: DefaultInterval,
	}

	if coll != nil {
		m.snap = coll.Collect()
		m.refreshRows()
	}

	return m
}

// DefaultInterval is the refresh period when none is given; MinInterval is the
// fastest allowed.  Below MinInterval the CPU and I/O deltas cover too little
// time to mean much, and the collector's own cost starts to show in its output.
const (
	DefaultInterval = time.Second
	MinInterval     = 250 * time.Millisecond
)

// WithInterval returns m refreshing every d, clamped to at least MinInterval.
// The cached sensors (GPU, volume capacity) keep their own TTLs regardless.
func (m Model) WithInterval(d time.Duration) Model {
	m.interval = max(d, MinInterval)
	return m
}

// Init starts the tick.  New already took the first snapshot synchronously, so
// the next collect is left to the first tick: one issued here would land
// milliseconds after New's and turn that sliver of an interval into CPU% noise.
func (m Model) Init() tea.Cmd {
	return tick(m.interval)
}

func tick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func collectCmd(coll collector.Collector) tea.Cmd {
	return func() tea.Msg {
		return snapshotMsg{coll.Collect()}
	}
}

func killCmd(pid int32, createTime int64) tea.Cmd {
	return func() tea.Msg {
		err := collector.KillProcess(pid, createTime)
		return killResultMsg{pid: pid, err: err}
	}
}

func searchCmd(query string) tea.Cmd {
	return func() tea.Msg {
		return searchResultMsg{err: websearch.Search(query)}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	// Forward every message to the table first so its own navigation keys work.
	// Not while an overlay is up: the overlay owns the keyboard, and a key that
	// closes it must not also move the selection underneath.
	if !m.confirming && !m.helping {
		var tblCmd tea.Cmd
		m.tbl, tblCmd = m.tbl.Update(msg)
		if tblCmd != nil {
			cmds = append(cmds, tblCmd)
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		cpuH := panels.CPUHeight(len(m.snap.CPU.CorePcts), m.width)
		m.tableH = computeTableHeight(m.height, cpuH)
		// bubbles v2's viewport renders nothing at all until it has a width, and
		// clips rows to it; v1 drew rows at their natural width when unset.
		m.tbl.SetWidth(m.width)
		m.tbl.SetHeight(m.tableH)
		m.tbl.SetColumns(panels.BuildColumns(msg.Width, panels.SortColFor(int(m.sortBy)), m.sortAsc))
		return m, tea.Batch(cmds...)

	case tickMsg:
		if m.flashTicks > 0 {
			m.flashTicks--
			if m.flashTicks == 0 {
				m.flash = ""
			}
		}
		cmds = append(cmds, tick(m.interval))
		if !m.collecting && m.coll != nil {
			m.collecting = true
			cmds = append(cmds, collectCmd(m.coll))
		}
		return m, tea.Batch(cmds...)

	case snapshotMsg:
		m.collecting = false
		if m.paused {
			s := msg.s
			m.held = &s
			return m, tea.Batch(cmds...)
		}
		m.snap = msg.s
		m.refreshRows()
		m.dropStaleConfirm()
		// Recompute table height now that we know the actual core count.
		cpuH := panels.CPUHeight(len(msg.s.CPU.CorePcts), m.width)
		m.tableH = computeTableHeight(m.height, cpuH)
		m.tbl.SetHeight(m.tableH)
		return m, tea.Batch(cmds...)

	case killResultMsg:
		if msg.err != nil {
			m.setFlash(killErrorText(msg.err))
		} else {
			m.setFlash(fmt.Sprintf("killed PID %d", msg.pid))
		}
		return m, tea.Batch(cmds...)

	case searchResultMsg:
		m.searching = false
		// Surfaced in the status bar rather than dropped: a failed launch opens no
		// window, so without this the key looks dead.
		if msg.err != nil {
			m.setFlash(msg.err.Error())
		}
		return m, tea.Batch(cmds...)

	// KeyPressMsg rather than the KeyMsg interface: v2 also delivers key
	// releases, and matching both would run every action twice per keystroke.
	case tea.KeyPressMsg:
		// ctrl+c quits from anywhere, overlays included.  [q] deliberately does
		// not: on the kill prompt it sits next to [n], and on the help screen
		// "any key closes this" should not include quitting.
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		var newModel tea.Model
		var keyCmd tea.Cmd
		switch {
		case m.helping:
			m.helping = false
			newModel = m
		case m.confirming:
			newModel, keyCmd = m.handleConfirmKey(msg)
		default:
			newModel, keyCmd = m.handleNormalKey(msg)
		}
		resModel := newModel.(Model)
		if keyCmd != nil {
			cmds = append(cmds, keyCmd)
		}
		return resModel, tea.Batch(cmds...)
	}
	return m, tea.Batch(cmds...)
}

func (m Model) handleNormalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit

	case key.Matches(msg, m.keys.SortInvert):
		m.sortAsc = !m.sortAsc
		m.tbl.SetColumns(panels.BuildColumns(m.width, panels.SortColFor(int(m.sortBy)), m.sortAsc))
		m.refreshRows()

	case key.Matches(msg, m.keys.Sort):
		m.sortBy = (m.sortBy + 1) % sortFieldCount
		m.sortAsc = sortDefaultAsc[m.sortBy]
		m.tbl.SetColumns(panels.BuildColumns(m.width, panels.SortColFor(int(m.sortBy)), m.sortAsc))
		m.refreshRows()

	case key.Matches(msg, m.keys.Help):
		m.helping = true

	case key.Matches(msg, m.keys.Pause):
		m.paused = !m.paused
		if !m.paused && m.held != nil {
			m.snap, m.held = *m.held, nil
			m.refreshRows()
			m.dropStaleConfirm()
		}

	case key.Matches(msg, m.keys.Tree):
		m.treeView = !m.treeView
		m.refreshRows()

	case key.Matches(msg, m.keys.CycleGPU):
		if n := len(m.snap.GPUs); n > 1 {
			m.gpuIdx = (m.gpuIdx + 1) % n
		}

	case key.Matches(msg, m.keys.CycleIO):
		// A no-op when every slot is already on screen, exactly as [g] is a no-op
		// with a single GPU.  The rotation set is a compile-time constant, so the
		// index can never point at something that has gone away.
		if rotatingSlots(m.width) < int(rotationCount) {
			m.rotIdx = (m.rotIdx + 1) % rotationCount
		}

	case key.Matches(msg, m.keys.Kill):
		if pid, row, ok := m.selectedRow(); ok {
			m.confirming = true
			// The rendered cell carries the tree prefix and the self marker, so it is
			// only a fallback for the name.
			m.confirm = confirmState{pid: pid, name: strings.TrimSpace(row[1])}
			if p, ok := findProc(m.snap.Procs, pid); ok {
				m.confirm.name = p.Name
				m.confirm.createTime = p.CreateTime
				m.confirm.hostsWtop = p.Self
			}
		}

	case key.Matches(msg, m.keys.Search):
		// The name is taken from the snapshot, not row[1]: the rendered cell
		// carries the tree prefix and the self marker.
		if m.searching {
			break
		}
		if pid, _, ok := m.selectedRow(); ok {
			if q := searchQuery(m.snap.Procs, pid); q != "" {
				m.searching = true
				return m, searchCmd(q)
			}
		}
	}
	return m, nil
}

// selectedRow returns the PID and the rendered cells of the highlighted row.
// The PID is parsed back out of the rendered cell because the table cursor is
// the only selection state the model keeps.
func (m Model) selectedRow() (int32, table.Row, bool) {
	rows := m.tbl.Rows()
	cur := m.tbl.Cursor()
	if cur < 0 || cur >= len(rows) {
		return 0, nil, false
	}
	row := rows[cur]
	pid := rowPID(row)
	if pid <= 0 {
		return 0, nil, false
	}
	return pid, row, true
}

// dropStaleConfirm closes the kill confirmation once its process has exited.
// The overlay can sit open for any length of time, and if the PID is recycled
// meanwhile, [y] would otherwise be aimed at an unrelated process.
// KillProcess re-checks the creation time as well; this just makes sure the
// prompt never shows a process that is no longer there.
func (m *Model) dropStaleConfirm() {
	if !m.confirming {
		return
	}
	p, ok := findProc(m.snap.Procs, m.confirm.pid)
	if ok && p.CreateTime == m.confirm.createTime {
		return
	}
	m.confirming = false
	m.setFlash(fmt.Sprintf("PID %d exited; kill cancelled", m.confirm.pid))
}

// killErrorText turns a failed kill into something the user can act on.  The
// raw "open process 1234: Access is denied." says what failed but not what to do
// about it.  ERROR_ACCESS_DENIED satisfies fs.ErrPermission through
// syscall.Errno.Is on Windows, so this needs no platform split.
func killErrorText(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return "kill: access denied (protected process, or run wtop elevated)"
	}
	return err.Error()
}

// flashDuration is how many ticks an action message stays in the status bar.
const flashDuration = 5

func (m *Model) setFlash(s string) {
	m.flash = s
	m.flashTicks = flashDuration
}

// findProc returns the snapshot entry for pid.
func findProc(procs []collector.ProcSnapshot, pid int32) (collector.ProcSnapshot, bool) {
	for _, p := range procs {
		if p.PID == pid {
			return p, true
		}
	}
	return collector.ProcSnapshot{}, false
}

// rowPID parses the PID cell of a rendered row, or returns 0.
func rowPID(r table.Row) int32 {
	if len(r) == 0 {
		return 0
	}
	n, err := strconv.ParseInt(r[0], 10, 32)
	if err != nil {
		return 0
	}
	return int32(n)
}

func (m Model) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Confirm):
		m.confirming = false
		return m, killCmd(m.confirm.pid, m.confirm.createTime)
	case key.Matches(msg, m.keys.Cancel):
		m.confirming = false
	}
	return m, nil
}

// View declares the frame and the terminal modes it needs.  The alternate screen
// used to be tea.WithAltScreen on the program; v2 takes it from every View.
//
// Mouse capture is deliberately off.  Nothing consumes mouse events —
// bubbles/table has no mouse handling — so capturing them only stopped the
// terminal's own drag-to-select, which is how a PID or name gets copied.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render returns the frame's content.  Kept separate from View so the tests can
// measure the rendered text directly.
func (m Model) render() string {
	if m.width == 0 {
		return "Initialising…"
	}
	// The overlays replace the whole screen, so render nothing beneath them.
	if m.helping {
		return renderHelpOverlay(m.keys, m.width, m.height)
	}
	if m.confirming {
		return renderConfirmOverlay(m.confirm, m.width, m.height)
	}

	// Row 1: CPU full width — height adapts to core count automatically
	cpuRow := panels.CPU(m.snap.CPU, m.width)

	// Row 2: Memory, then the rotating slots.
	metricsRow := m.metricsRow()

	// Row 3: Process table — re-render the selected row at full terminal width so
	// the highlight background isn't broken by per-cell ANSI resets.
	tblView := m.extendSelectedRow(m.tbl.View())

	// Row 4: Status bar
	status := m.statusBar()

	return lipgloss.JoinVertical(lipgloss.Left, cpuRow, metricsRow, tblView, status)
}

// metricsRow lays out the Memory panel plus the visible rotating slots.
func (m Model) metricsRow() string {
	k := rotatingSlots(m.width)
	boxes := k + 1 // Mem is always present

	// Integer division leaves a remainder; the last box absorbs it, matching the
	// existing "netW := width - memW - gpuW" idiom.
	each := m.width / boxes
	rendered := make([]string, 0, boxes)
	rendered = append(rendered, panels.Mem(m.snap.Mem, each, metricsPanelInnerH))
	used := each

	for i := 0; i < k; i++ {
		w := each
		if i == k-1 {
			w = m.width - used
		}
		used += each

		slot := rotationSlot((int(m.rotIdx) + i) % int(rotationCount))
		rendered = append(rendered, m.renderSlot(slot, w))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, rendered...)
}

func (m Model) renderSlot(slot rotationSlot, width int) string {
	switch slot {
	case slotNet:
		return panels.Net(m.snap.Net, width, metricsPanelInnerH)
	case slotDisk:
		return panels.Disk(m.snap.Disks, m.snap.Volumes, width, metricsPanelInnerH)
	default:
		gpuSnap, gpuIdx, gpuTotal := currentGPU(m.snap.GPUs, m.gpuIdx)
		return panels.GPU(gpuSnap, gpuIdx, gpuTotal, width, metricsPanelInnerH)
	}
}

func (m Model) statusBar() string {
	sortLabel := fmt.Sprintf("sort:%s", sortLabels[m.sortBy])
	gpuHint := ""
	if len(m.snap.GPUs) > 1 {
		gpuHint = "  [g] gpu"
	}
	ioHint := ""
	if rotatingSlots(m.width) < int(rotationCount) && m.width >= 100 {
		// Gated at 100 rather than the 90 the wide hint tier uses: the left cluster
		// is already ~78 cells there, and another hint would push it into the gap.
		ioHint = "  [i] io"
	}
	treeHint := "  [t] tree"
	if m.treeView {
		treeHint = "  [t] tree●"
	}
	searchHint := ""
	if m.width >= 100 {
		// Gated at 100 for the same reason as ioHint: at 90 the left cluster is
		// already ~78 cells and another hint closes the gap to the right cluster.
		searchHint = "  [?] search"
	}

	var hint string
	// [h] is in every tier: it is the way to everything a tier leaves out.  It
	// took the place of "[↑↓/jk] scroll" in the wide tier — arrow keys need no
	// hint, and the help lists j/k — because at 100 columns the extra cells pushed
	// the never-dropped version off the right of the bar.
	if m.width >= 90 {
		hint = fmt.Sprintf("[h] help  [q] quit  [s] %s  [d] invert  [x] kill%s%s%s%s", sortLabel, gpuHint, ioHint, treeHint, searchHint)
	} else if m.width >= 70 {
		hint = fmt.Sprintf("[h] help  [q] quit  [s] %s  [d] inv  [x] kill%s%s%s", sortLabel, gpuHint, ioHint, treeHint)
	} else {
		hint = fmt.Sprintf("[h] help  [q] quit  [s] %s  [x] kill", sortLabels[m.sortBy])
	}

	// Plain text, first, and unmissable: a frozen process list that does not
	// say so reads as a hung or idle machine.
	if m.paused {
		hint = "PAUSED [z] resume  " + hint
	} else if m.width >= 120 {
		hint += "  [z] pause"
	}

	errStr := ""
	if len(m.snap.Degraded) > 0 {
		errStr = "  degraded:" + strings.Join(m.snap.Degraded, ",")
	}
	if m.flash != "" {
		errStr += "  " + m.flash
	}

	left := hint + errStr

	// styleStatusBar pads one cell on each side, so the text budget is two cells
	// narrower than the terminal.  Clipping to m.width instead overflows that
	// budget and wraps the bar onto a second line, pushing the view past the
	// terminal height.
	inner := m.width - 2
	if inner < 0 {
		inner = 0
	}

	leftLen := lipgloss.Width(left)
	// -1 leaves room for the single-space minimum gap between the clusters.
	right := m.statusRight(inner - leftLen - 1)
	rightLen := lipgloss.Width(right)

	gap := inner - leftLen - rightLen
	if gap < 1 {
		gap = 1
	}

	bar := left + fmt.Sprintf("%*s", gap, "") + right
	if ansi.StringWidth(bar) > inner {
		bar = ansi.Truncate(bar, inner, "")
	}
	return styleStatusBar.Width(m.width).Render(bar)
}

// statusRight builds the status bar's right-hand cluster to fit in budget cells.
//
// Rather than pinning each field to a hard width breakpoint, the cluster is
// assembled from everything eligible and then thinned until it fits: terminal
// width is only half the equation, since the left cluster and the hostname both
// vary in length. Fixed breakpoints alone would leave a 15-character hostname
// colliding with the hints on the very machines where the bar matters most.
//
// dropOrder encodes what is given up first. The clock is the least actionable
// number; uptime is next. Then the hostname, which is static and usually already
// known to whoever is looking at the screen. Battery outlives all of them: on a
// laptop the charge state is the one thing worth knowing at any width, and it is
// the only field here that can be urgent. The version is never dropped.
func (m Model) statusRight(budget int) string {
	if budget <= 0 || m.width < 50 {
		return ""
	}

	const (
		iUptime = iota
		iClock
		iPower
		iHost
		iVersion
		nParts
	)
	long := m.width >= 130

	parts := [nParts]string{
		iUptime:  fmtUptime(m.snap.Host.Uptime, long),
		iClock:   fmtClock(m.snap.CPU.EffectiveMHz),
		iPower:   fmtPower(m.snap.Power, long),
		iVersion: "wtop " + version.Version,
	}
	if m.width >= 80 {
		parts[iHost] = m.hostname
	}

	dropOrder := [...]int{iClock, iUptime, iHost, iPower}
	for i := 0; ; i++ {
		if joined := joinStatus(parts[:]...); lipgloss.Width(joined) <= budget {
			return joined
		}
		if i >= len(dropOrder) {
			// Only the version is left and it still does not fit; the caller clips.
			return joinStatus(parts[:]...)
		}
		parts[dropOrder[i]] = ""
	}
}

// joinStatus joins the non-empty parts of the status bar's right cluster.  Parts
// go missing routinely — no battery, no clock counter, uptime not yet read — and
// skipping them here keeps every caller from having to check.
func joinStatus(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "  ")
}

// fmtUptime renders uptime as "up 3d 04:12" (long) or "up 3d04h" (short).
func fmtUptime(d time.Duration, long bool) string {
	if d <= 0 {
		return ""
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if long {
		if days > 0 {
			return fmt.Sprintf("up %dd %02d:%02d", days, hours, mins)
		}
		return fmt.Sprintf("up %02d:%02d", hours, mins)
	}
	if days > 0 {
		return fmt.Sprintf("up %dd%02dh", days, hours)
	}
	return fmt.Sprintf("up %dh%02dm", hours, mins)
}

func fmtClock(mhz float64) string {
	if mhz <= 0 {
		return ""
	}
	return fmt.Sprintf("%.2fGHz", mhz/1000)
}

// fmtPower renders the AC/battery state, or "" when no battery is installed —
// a desktop should not carry a permanently empty slot in its status bar.
//
// Urgency is spelled out in words rather than colour on purpose: the bar is
// clipped to width as a plain string, and an escape sequence cut in half would
// corrupt the terminal.  Same reason the column headers stay plain text.
func fmtPower(p collector.PowerSnapshot, long bool) string {
	if !p.Present {
		return ""
	}

	label := "BAT"
	if p.AC == collector.ACOnline {
		label = "AC"
	}

	out := label
	if p.PctValid {
		out = fmt.Sprintf("%s %.0f%%", label, p.Pct)
	}

	switch p.State {
	case collector.BatteryCharging:
		out += "▲"
	case collector.BatteryDischarging:
		out += "▼"
	}

	if long && p.RemainingValid && p.State == collector.BatteryDischarging {
		h := int(p.Remaining.Hours())
		m := int(p.Remaining.Minutes()) % 60
		out += fmt.Sprintf(" %d:%02d", h, m)
	}
	if p.PctValid && p.Pct < 10 && p.State != collector.BatteryCharging {
		out += " LOW"
	}
	if p.Saver {
		out += " SAVER"
	}
	return out
}

// The metrics row is a fixed Memory column plus as many rotating slots as the
// terminal can hold.  Slots page through rotationSet with [i].
//
// At the default offset the rendering is identical to what earlier versions
// showed at every width — Mem+GPU below 110, Mem+GPU+Net at 110 — with Disk
// added as a fourth box once there is room.  Nothing moves for existing users;
// [i] simply reaches panels that were previously unreachable at that width.
type rotationSlot int

const (
	slotGPU rotationSlot = iota
	slotNet
	slotDisk
	rotationCount
)

// Widths at which a further rotating slot fits.  160/4 = 40 outer = 36 inner is
// the point at which the GPU clocks line and the Net interface lines stop being
// truncated, so the threshold is derived rather than picked.
const (
	threeSlotMinWidth = 110
	fourSlotMinWidth  = 160
)

// rotatingSlots is how many of the rotation set are on screen at this width.
func rotatingSlots(width int) int {
	switch {
	case width >= fourSlotMinWidth:
		return 3
	case width >= threeSlotMinWidth:
		return 2
	default:
		return 1
	}
}

func computeTableHeight(termH, cpuOuterH int) int {
	// bubbles/table SetHeight(h) renders exactly h lines: it subtracts the header
	// internally (viewport.Height = h - headerHeight), so the header must NOT be
	// reserved again here or the view comes up short and wastes process rows.
	reserved := cpuOuterH + (metricsPanelInnerH + 2) + statusBarH
	h := termH - reserved
	if h < 3 {
		h = 3
	}
	return h
}

// extendSelectedRow finds the selected row in the rendered table view, strips its
// ANSI codes, and re-renders it with a solid full-width background highlight.
// Per-cell \x1b[m resets in bubbles/table prevent the Selected style from covering
// the whole row; replacing the line with a clean plain-text render avoids that.
func (m Model) extendSelectedRow(view string) string {
	if m.width == 0 {
		return view
	}
	selectedRow := m.tbl.SelectedRow()
	if len(selectedRow) == 0 {
		return view
	}
	selectedPID := selectedRow[0]

	lines := strings.Split(view, "\n")
	lineIdx := -1
	for i := 2; i < len(lines); i++ {
		plain := stripANSI(lines[i])
		if len(plain) > 1+panels.PidW {
			pidPart := strings.TrimSpace(plain[1 : 1+panels.PidW])
			if pidPart == selectedPID {
				lineIdx = i
				break
			}
		}
	}

	if lineIdx == -1 || lineIdx >= len(lines) {
		return view
	}

	// Clip before styling: below ~50 columns bubbles/table's own columns are wider
	// than the terminal, and handing an over-long line to a Width() style wraps it
	// onto a second row, making the view taller than the terminal.
	plain := stripANSI(lines[lineIdx])
	if ansi.StringWidth(plain) > m.width {
		plain = ansi.Truncate(plain, m.width, "")
	}
	lines[lineIdx] = lipgloss.NewStyle().
		Background(lipgloss.Color("57")).
		Foreground(lipgloss.Color("229")).
		Width(m.width).
		Render(plain)
	return strings.Join(lines, "\n")
}

// buildRows returns table rows for the current snapshot, using either flat or
// tree layout depending on m.treeView.
func (m Model) buildRows() []table.Row {
	if m.treeView {
		return panels.BuildTreeRows(m.snap.Procs, int(m.sortBy), m.sortAsc)
	}
	return buildSortedRows(m.snap.Procs, m.sortBy, m.sortAsc)
}

func buildSortedRows(procs []collector.ProcSnapshot, sortBy SortField, ascending bool) []table.Row {
	sorted := slices.Clone(procs)
	slices.SortFunc(sorted, func(a, b collector.ProcSnapshot) int {
		return panels.CompareProcs(a, b, int(sortBy), ascending)
	})
	return panels.BuildRows(sorted)
}

// refreshRows rebuilds the table and keeps the cursor on the process it was on.
//
// bubbles/table stores the selection as a row index, and rows re-sort every
// tick, so without this the highlight stayed put while the processes moved
// under it — and [x] or [?] acted on whatever had slid into that row.  If the
// process has gone, the cursor keeps its index.
//
// The cursor is moved with MoveUp/MoveDown rather than SetCursor: SetCursor
// does not adjust the viewport offset, so a long jump left the selected row
// off-screen.
func (m *Model) refreshRows() {
	pid, _, had := m.selectedRow()
	rows := m.buildRows()
	m.tbl.SetRows(rows)
	if !had {
		return
	}
	want := slices.IndexFunc(rows, func(r table.Row) bool { return rowPID(r) == pid })
	if want < 0 {
		return
	}
	switch d := want - m.tbl.Cursor(); {
	case d > 0:
		m.tbl.MoveDown(d)
	case d < 0:
		m.tbl.MoveUp(-d)
	}
}

// currentGPU returns the snapshot, 0-based index, and total count to pass to
// panels.GPU. Returns a zero snapshot (GPUSourceNone) when the slice is empty.
func currentGPU(gpus []collector.GPUSnapshot, idx int) (collector.GPUSnapshot, int, int) {
	if len(gpus) == 0 {
		return collector.GPUSnapshot{}, 0, 0
	}
	if idx >= len(gpus) {
		idx = 0
	}
	return gpus[idx], idx, len(gpus)
}
