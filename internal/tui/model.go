package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/alejandroSuch/wtsweep/internal/scan"
	"github.com/alejandroSuch/wtsweep/internal/update"
)

// Run launches the interactive cleanup TUI over the given target. The initial
// scan runs asynchronously so the spinner shows immediately. The target is
// resolved to an absolute path so the title is meaningful (e.g. "." or ".."
// become the real directory) and rescans are stable.
// version is the current build version for the background update check; "" or
// "dev" disables it.
func Run(target string, opts scan.Options, pruneBranch bool, version string) error {
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	_, err := tea.NewProgram(newModel(target, opts, pruneBranch, version), tea.WithAltScreen()).Run()
	return err
}

// displayPath collapses the home prefix to ~ for a compact, canonical title.
func displayPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		if strings.HasPrefix(p, home+string(os.PathSeparator)) {
			return "~" + p[len(home):]
		}
	}
	return p
}

// row is one rendered line: either a repo header or a worktree.
type row struct {
	header  bool
	repo    string
	repoIdx int
	wtIdx   int
}

// scannedMsg carries the result of an async scan. note, when set, becomes the
// status line (used to report a removal that preceded the rescan).
type scannedMsg struct {
	repos []scan.Repo
	err   error
	note  string
}

// removeTarget is one worktree queued for removal.
type removeTarget struct {
	repo, path, branch     string
	unsafe, merged, locked bool
}

// progressMsg reports one repo finishing during a scan.
type progressMsg struct {
	done, total int
	name        string
}

// progressDoneMsg signals the progress channel has closed.
type progressDoneMsg struct{}

type model struct {
	target string
	opts   scan.Options
	repos  []scan.Repo
	rows   []row

	cursor      int
	offset      int // index of the first visible row (scroll position)
	width       int
	height      int
	selected    map[string]bool // keyed by worktree path
	force       bool            // include unsafe worktrees when deleting
	confirm     bool            // showing the delete confirmation
	loading     bool            // a scan is in flight
	loadMsg     string          // what the spinner is doing
	scanName    string          // repo currently reported by scan progress
	pruneBranch bool            // delete the local branch when removing a merged worktree
	version     string          // current build; drives the background update check
	updateMsg   string          // "↑ vX available" once the check finds a newer release
	progress    chan progressMsg
	status      string
	spinner     spinner.Model
}

func newModel(target string, opts scan.Options, pruneBranch bool, version string) model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = styleCursor
	return model{
		target:      target,
		opts:        opts,
		selected:    map[string]bool{},
		loading:     true,
		loadMsg:     "scanning",
		pruneBranch: pruneBranch,
		version:     version,
		progress:    make(chan progressMsg, 128),
		spinner:     sp,
	}
}

// updateResultMsg carries the background update check's outcome.
type updateResultMsg struct{ notice string }

// updateCmd checks for a newer release off the event loop.
func (m model) updateCmd() tea.Cmd {
	v := m.version
	return func() tea.Msg {
		if tag, ok := update.Check(v); ok {
			return updateResultMsg{notice: "↑ " + tag + " available (go install …@latest)"}
		}
		return updateResultMsg{}
	}
}

// scanCmd performs the scan off the event loop, streaming per-repo progress on
// m.progress and closing it when done.
func (m model) scanCmd() tea.Cmd {
	target, opts, ch := m.target, m.opts, m.progress
	return func() tea.Msg {
		repos, err := scan.ScanWithProgress(target, opts, func(done, total int, name string) {
			select {
			case ch <- progressMsg{done: done, total: total, name: name}:
			default: // progress is best-effort; never block the scan
			}
		})
		close(ch)
		return scannedMsg{repos: repos, err: err}
	}
}

// waitProgress blocks on the next progress event (or channel close).
func waitProgress(ch chan progressMsg) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return progressDoneMsg{}
		}
		return p
	}
}

// startScan enters the loading state and kicks off an async scan + spinner.
func (m *model) startScan(what string) tea.Cmd {
	m.loading = true
	m.loadMsg = what
	m.scanName = ""
	m.progress = make(chan progressMsg, 128)
	return tea.Batch(m.spinner.Tick, m.scanCmd(), waitProgress(m.progress))
}

func (m *model) load(repos []scan.Repo) {
	m.repos = repos
	m.rows = m.rows[:0]
	for ri, r := range repos {
		m.rows = append(m.rows, row{header: true, repo: r.Name, repoIdx: ri})
		for wi := range r.Worktrees {
			m.rows = append(m.rows, row{repoIdx: ri, wtIdx: wi})
		}
	}
	if m.cursor >= len(m.rows) {
		m.cursor = 0
	}
	m.moveToSelectable(1)
}

func (m *model) wtAt(r row) *scan.Worktree {
	if r.header {
		return nil
	}
	return &m.repos[r.repoIdx].Worktrees[r.wtIdx]
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spinner.Tick, m.scanCmd(), waitProgress(m.progress)}
	if m.version != "" {
		cmds = append(cmds, m.updateCmd())
	}
	return tea.Batch(cmds...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ensureVisible()
		return m, nil
	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case progressMsg:
		m.scanName = msg.name
		m.loadMsg = fmt.Sprintf("scanning %d/%d", msg.done, msg.total)
		return m, waitProgress(m.progress)
	case progressDoneMsg:
		return m, nil
	case updateResultMsg:
		m.updateMsg = msg.notice
		return m, nil
	case scannedMsg:
		m.loading = false
		m.scanName = ""
		if msg.err != nil {
			m.status = "scan error: " + msg.err.Error()
			return m, nil
		}
		m.load(msg.repos)
		m.ensureVisible()
		if msg.note != "" {
			m.status = msg.note
		}
		return m, nil
	case tea.KeyMsg:
		if m.confirm {
			return m.updateConfirm(msg)
		}
		return m.updateKey(msg)
	}
	return m, nil
}

func (m model) updateKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	// While a scan is in flight only quit is honored; navigation would race
	// with the incoming results.
	if m.loading {
		if s := key.String(); s == "q" || s == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	}
	switch key.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		m.cursor--
		m.moveToSelectable(-1)
	case "down", "j":
		m.cursor++
		m.moveToSelectable(1)
	case "pgup", "ctrl+u":
		m.cursor -= m.pageSize()
		m.moveToSelectable(-1)
	case "pgdown", "ctrl+d":
		m.cursor += m.pageSize()
		m.moveToSelectable(1)
	case "g", "home":
		m.cursor = 0
		m.moveToSelectable(1)
	case "G", "end":
		m.cursor = len(m.rows) - 1
		m.moveToSelectable(-1)
	case " ":
		m.toggle()
	case "a":
		m.selectByVerdict(scan.VerdictSafe)
	case "f":
		m.force = !m.force
		m.status = fmt.Sprintf("force mode: %v (include unsafe on delete)", m.force)
	case "r":
		return m, m.startScan("rescanning")
	case "d":
		if m.countSelected() > 0 {
			m.confirm = true
		} else {
			m.status = "nothing selected"
		}
	}
	m.ensureVisible()
	return m, nil
}

func (m model) updateConfirm(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "y", "enter":
		m.confirm = false
		targets, skipped := m.gatherTargets()
		if len(targets) == 0 {
			if skipped > 0 {
				m.status = fmt.Sprintf("skipped %d needing force: unsafe or git-locked (press f)", skipped)
			} else {
				m.status = "nothing to remove"
			}
			return m, nil
		}
		return m, m.startRemoval(targets, skipped)
	case "n", "esc", "q":
		m.confirm = false
		m.status = "cancelled"
	}
	return m, nil
}

// viewportRows is how many list rows fit between the header and footer.
func (m model) viewportRows() int {
	chrome := 6 // title + blank + column header + footer help + status + margin
	if m.confirm {
		chrome += 3 // the bordered alert window takes extra lines
	}
	if m.updateMsg != "" {
		chrome++ // the update badge adds a footer line
	}
	if m.height <= 0 {
		return 20 // before the first WindowSizeMsg
	}
	if n := m.height - chrome; n > 0 {
		return n
	}
	return 1
}

func (m model) pageSize() int {
	if n := m.viewportRows() - 1; n > 0 {
		return n
	}
	return 1
}

// ensureVisible scrolls the offset so the cursor stays within the viewport.
func (m *model) ensureVisible() {
	vp := m.viewportRows()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+vp {
		m.offset = m.cursor - vp + 1
	}
	maxOffset := len(m.rows) - vp
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// moveToSelectable advances the cursor past header rows in the given direction.
func (m *model) moveToSelectable(dir int) {
	for m.cursor >= 0 && m.cursor < len(m.rows) && m.rows[m.cursor].header {
		m.cursor += dir
	}
	if m.cursor < 0 {
		m.cursor = 0
		for m.cursor < len(m.rows) && m.rows[m.cursor].header {
			m.cursor++
		}
	}
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
		for m.cursor >= 0 && m.rows[m.cursor].header {
			m.cursor--
		}
	}
}

func (m *model) toggle() {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return // no selectable row (e.g. a bare repo with no linked worktrees)
	}
	wt := m.wtAt(m.rows[m.cursor])
	if wt == nil || wt.Verdict == scan.VerdictLocked {
		return
	}
	if m.selected[wt.Path] {
		delete(m.selected, wt.Path)
	} else {
		m.selected[wt.Path] = true
	}
}

func (m *model) selectByVerdict(v scan.Verdict) {
	n := 0
	for i := range m.repos {
		for j := range m.repos[i].Worktrees {
			wt := &m.repos[i].Worktrees[j]
			if wt.Verdict == v {
				m.selected[wt.Path] = true
				n++
			}
		}
	}
	m.status = fmt.Sprintf("selected %d %s worktree(s)", n, v)
}

func (m *model) countSelected() int { return len(m.selected) }

// selectedSize sums the on-disk size of the selected worktrees (0 unless the
// scan was run with --size).
func (m *model) selectedSize() int64 {
	var mb int64
	for i := range m.repos {
		for j := range m.repos[i].Worktrees {
			wt := &m.repos[i].Worktrees[j]
			if m.selected[wt.Path] {
				mb += wt.ReclaimMB
			}
		}
	}
	return mb
}

// reclaimableSize sums the size of every removable (non-locked) worktree.
func (m *model) reclaimableSize() int64 {
	var mb int64
	for i := range m.repos {
		for j := range m.repos[i].Worktrees {
			if wt := &m.repos[i].Worktrees[j]; wt.Verdict != scan.VerdictLocked {
				mb += wt.ReclaimMB
			}
		}
	}
	return mb
}

// fmtMB renders a megabyte count as MB or GB.
func fmtMB(mb int64) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", float64(mb)/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

// gatherTargets builds the removal list from the current selection, and counts
// unsafe worktrees skipped because force is not active.
func (m *model) gatherTargets() (targets []removeTarget, skipped int) {
	for i := range m.repos {
		repoPath := m.repos[i].Path
		for j := range m.repos[i].Worktrees {
			wt := &m.repos[i].Worktrees[j]
			if !m.selected[wt.Path] {
				continue
			}
			unsafe := wt.Verdict == scan.VerdictUnsafe
			// Both local work at risk and a git lock need force to remove.
			if (unsafe || wt.GitLocked) && !m.force {
				skipped++
				continue
			}
			targets = append(targets, removeTarget{repo: repoPath, path: wt.Path, branch: wt.Branch, unsafe: unsafe, merged: wt.Merged, locked: wt.GitLocked})
		}
	}
	return targets, skipped
}

// startRemoval runs the removals asynchronously (with spinner + progress) and
// rescans afterwards, so the UI stays responsive and shows what's happening.
func (m *model) startRemoval(targets []removeTarget, skipped int) tea.Cmd {
	m.selected = map[string]bool{}
	m.loading = true
	m.loadMsg = "removing"
	m.scanName = ""
	m.progress = make(chan progressMsg, 128)
	return tea.Batch(m.spinner.Tick, m.removeCmd(targets, skipped), waitProgress(m.progress))
}

func (m model) removeCmd(targets []removeTarget, skipped int) tea.Cmd {
	ch, force, prune := m.progress, m.force, m.pruneBranch
	target, opts := m.target, m.opts
	return func() tea.Msg {
		total := len(targets)
		var ok, failed int
		for i, t := range targets {
			if err := scan.Remove(t.repo, t.path, force || t.unsafe); err != nil {
				failed++
			} else {
				ok++
				if prune && t.merged {
					scan.DeleteBranch(t.repo, t.branch, true)
				}
			}
			select {
			case ch <- progressMsg{done: i + 1, total: total, name: "removing " + filepath.Base(t.path)}:
			default:
			}
		}
		repos, serr := scan.ScanWithProgress(target, opts, func(done, total int, name string) {
			select {
			case ch <- progressMsg{done: done, total: total, name: name}:
			default:
			}
		})
		close(ch)
		note := fmt.Sprintf("removed %d, failed %d", ok, failed)
		if skipped > 0 {
			note += fmt.Sprintf(", skipped %d (need force)", skipped)
		}
		return scannedMsg{repos: repos, err: serr, note: note}
	}
}

var (
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	styleCursor  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleColHead = lipgloss.NewStyle().Bold(true).Underline(true).Foreground(lipgloss.Color("7"))
	verdictStyle = map[scan.Verdict]lipgloss.Style{
		scan.VerdictSafe:   lipgloss.NewStyle().Foreground(lipgloss.Color("10")),
		scan.VerdictReview: lipgloss.NewStyle().Foreground(lipgloss.Color("11")),
		scan.VerdictUnsafe: lipgloss.NewStyle().Foreground(lipgloss.Color("9")),
		scan.VerdictLocked: styleDim,
	}
)

func (m model) View() string {
	// First load: nothing to show yet but the spinner and current directory.
	if m.loading && len(m.repos) == 0 {
		where := m.scanName
		if where == "" {
			where = displayPath(m.target)
		}
		return fmt.Sprintf("\n  %s %s  %s\n", m.spinner.View(),
			m.loadMsg, styleDim.Render(where))
	}

	var b strings.Builder
	vp := m.viewportRows()
	end := m.offset + vp
	if end > len(m.rows) {
		end = len(m.rows)
	}
	scroll := ""
	if len(m.rows) > vp {
		scroll = styleDim.Render(fmt.Sprintf("  [%d-%d/%d]", m.offset+1, end, len(m.rows)))
	}
	busy := ""
	if m.loading {
		busy = "  " + m.spinner.View() + " " + styleDim.Render(m.loadMsg)
	}
	total := ""
	if m.opts.WithSize {
		total = styleDim.Render("  · " + fmtMB(m.reclaimableSize()) + " reclaimable")
	}
	b.WriteString(styleHeader.Render("wtsweep") + styleDim.Render("  "+displayPath(m.target)) + total + scroll + busy + "\n\n")

	// Fixed column header (does not scroll with the list). The 6-space lead
	// aligns past the cursor (2) + checkbox (3) + gap (1) of each row.
	b.WriteString(styleColHead.Render(
		"      "+fmt.Sprintf("%-6s %-28s %8s %4s  %s", "verdict", "branch", "size", "age", "reasons")) + "\n")

	for i := m.offset; i < end; i++ {
		r := m.rows[i]
		if r.header {
			b.WriteString(styleHeader.Render(r.repo) + "\n")
			continue
		}
		wt := m.wtAt(r)
		cursor := "  "
		if i == m.cursor {
			cursor = styleCursor.Render("▸ ")
		}
		box := "[ ]"
		if m.selected[wt.Path] {
			box = "[x]"
		}
		if wt.Verdict == scan.VerdictLocked {
			box = " · "
		}
		vs := verdictStyle[wt.Verdict]
		line := fmt.Sprintf("%s%s %s %-28s %6dMB %3dd  %s",
			cursor, box, vs.Render(fmt.Sprintf("%-6s", wt.Verdict)),
			trunc(wt.Branch, 28), wt.ReclaimMB, wt.AgeDays,
			styleDim.Render(strings.Join(wt.Reasons, ", ")))
		b.WriteString(line + "\n")
	}

	b.WriteString("\n" + m.footer())
	return b.String()
}

func (m model) footer() string {
	if m.confirm {
		return m.confirmAlert()
	}
	help := "↑/↓ move · space select · a all-safe · f force:%v · d delete · r rescan · q quit"
	sel := ""
	if n := m.countSelected(); n > 0 {
		s := fmt.Sprintf("%d selected", n)
		if m.opts.WithSize {
			s += " · frees " + fmtMB(m.selectedSize())
		}
		sel = "\n" + styleCursor.Render(s)
	}
	status := ""
	if m.status != "" {
		status = "\n" + styleDim.Render(m.status)
	}
	upd := ""
	if m.updateMsg != "" {
		upd = "\n" + styleCursor.Render(m.updateMsg)
	}
	return styleDim.Render(fmt.Sprintf(help, m.force)) + sel + status + upd
}

// confirmAlert renders the delete confirmation as a bordered alert window.
func (m model) confirmAlert() string {
	unsafe := 0
	for i := range m.repos {
		for j := range m.repos[i].Worktrees {
			wt := &m.repos[i].Worktrees[j]
			if m.selected[wt.Path] && wt.Verdict == scan.VerdictUnsafe {
				unsafe++
			}
		}
	}
	line := fmt.Sprintf("Delete %d worktree(s)", m.countSelected())
	if m.opts.WithSize {
		line += ", free " + fmtMB(m.selectedSize())
	}
	line += "?  [y] confirm  [n] cancel"
	switch {
	case unsafe > 0 && !m.force:
		line += "\n" + styleDim.Render(fmt.Sprintf("%d unsafe will be skipped (press n, then f to force)", unsafe))
	case unsafe > 0 && m.force:
		line += "\n" + verdictStyle[scan.VerdictUnsafe].Render(fmt.Sprintf("⚠ %d unsafe WILL be permanently deleted (loses local work)", unsafe))
	}
	border := lipgloss.Color("9") // red-ish alert for permanent delete
	if unsafe == 0 {
		border = lipgloss.Color("11")
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		Padding(0, 1).
		Render(line)
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
