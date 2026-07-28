package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/asuch/wtsweep/internal/scan"
)

// Run launches the interactive cleanup TUI over the given target.
func Run(target string, opts scan.Options) error {
	repos, err := scan.Scan(target, opts)
	if err != nil {
		return err
	}
	m := newModel(target, opts, repos)
	_, err = tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// row is one rendered line: either a repo header or a worktree.
type row struct {
	header  bool
	repo    string
	repoIdx int
	wtIdx   int
}

type model struct {
	target string
	opts   scan.Options
	repos  []scan.Repo
	rows   []row

	cursor   int
	selected map[string]bool // keyed by worktree path
	force    bool            // include unsafe worktrees when deleting
	confirm  bool            // showing the delete confirmation
	status   string
}

func newModel(target string, opts scan.Options, repos []scan.Repo) model {
	m := model{target: target, opts: opts, selected: map[string]bool{}}
	m.load(repos)
	return m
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

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if m.confirm {
		return m.updateConfirm(key)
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
	case " ":
		m.toggle()
	case "a":
		m.selectByVerdict(scan.VerdictSafe)
	case "f":
		m.force = !m.force
		m.status = fmt.Sprintf("force mode: %v (include unsafe on delete)", m.force)
	case "r":
		m.rescan()
	case "d":
		if m.countSelected() > 0 {
			m.confirm = true
		} else {
			m.status = "nothing selected"
		}
	}
	return m, nil
}

func (m model) updateConfirm(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "y", "enter":
		m.deleteSelected()
		m.confirm = false
	case "n", "esc", "q":
		m.confirm = false
		m.status = "cancelled"
	}
	return m, nil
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

func (m *model) deleteSelected() {
	var ok, skipped, failed int
	for i := range m.repos {
		repoPath := m.repos[i].Path
		for j := range m.repos[i].Worktrees {
			wt := &m.repos[i].Worktrees[j]
			if !m.selected[wt.Path] {
				continue
			}
			if wt.Verdict == scan.VerdictUnsafe && !m.force {
				skipped++
				continue
			}
			force := wt.Verdict == scan.VerdictUnsafe
			if err := scan.Remove(repoPath, wt.Path, force); err != nil {
				failed++
			} else {
				ok++
			}
		}
	}
	m.selected = map[string]bool{}
	m.rescan()
	msg := fmt.Sprintf("removed %d, failed %d", ok, failed)
	if skipped > 0 {
		msg += fmt.Sprintf(", skipped %d unsafe (press f to force)", skipped)
	}
	m.status = msg
}

func (m *model) rescan() {
	repos, err := scan.Scan(m.target, m.opts)
	if err != nil {
		m.status = "rescan error: " + err.Error()
		return
	}
	m.load(repos)
}

var (
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	styleCursor  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	styleDim     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	verdictStyle = map[scan.Verdict]lipgloss.Style{
		scan.VerdictSafe:   lipgloss.NewStyle().Foreground(lipgloss.Color("10")),
		scan.VerdictReview: lipgloss.NewStyle().Foreground(lipgloss.Color("11")),
		scan.VerdictUnsafe: lipgloss.NewStyle().Foreground(lipgloss.Color("9")),
		scan.VerdictLocked: styleDim,
	}
)

func (m model) View() string {
	var b strings.Builder
	b.WriteString(styleHeader.Render("wtsweep") + styleDim.Render("  "+m.target) + "\n\n")

	for i, r := range m.rows {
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
		unsafe := 0
		for i := range m.repos {
			for j := range m.repos[i].Worktrees {
				wt := &m.repos[i].Worktrees[j]
				if m.selected[wt.Path] && wt.Verdict == scan.VerdictUnsafe {
					unsafe++
				}
			}
		}
		warn := ""
		if unsafe > 0 && !m.force {
			warn = styleDim.Render(fmt.Sprintf("  (%d unsafe will be skipped)", unsafe))
		} else if unsafe > 0 && m.force {
			warn = verdictStyle[scan.VerdictUnsafe].Render(fmt.Sprintf("  (%d unsafe WILL be force-removed)", unsafe))
		}
		return fmt.Sprintf("delete %d selected worktree(s)? [y/n]%s", m.countSelected(), warn)
	}
	help := "↑/↓ move · space select · a all-safe · f force:%v · d delete · r rescan · q quit"
	status := ""
	if m.status != "" {
		status = "\n" + styleDim.Render(m.status)
	}
	return styleDim.Render(fmt.Sprintf(help, m.force)) + status
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
