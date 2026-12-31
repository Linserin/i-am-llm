package main

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const (
	focusContent = iota // Left reader pane
	focusToc            // Right chapter pane
)

// section is a Markdown heading chapter.
type section struct {
	line  int
	title string
	level int
}

// renderLine is a wrapped display line; src points back to the source line for highlighting.
type renderLine struct {
	src  int
	text string
}

type model struct {
	addr     string
	title    string
	body     string
	loading  bool
	err      error
	ready    bool
	w, h     int
	lines    []string     // source content split by line
	render   []renderLine // wrapped display lines
	headings map[int]int  // source line -> section index
	sections []section
	sel      int // currently selected section
	tocOff   int // chapter pane scroll offset
	offset   int // reader scroll offset (rendered lines)
	focus    int // active pane (toggled with Tab)
}

// ---------- Styles (dark terminal) ----------

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("243"))

	// Highlight for the selected section in the reader; stronger when the chapter pane has focus.
	hlSoft = lipgloss.NewStyle().Background(lipgloss.Color("236"))
	hlBold = lipgloss.NewStyle().Background(lipgloss.Color("237"))

	h1Style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	h2Style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	h3Style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("120"))

	tocSelFocusStyle = lipgloss.NewStyle().Bold(true).
				Foreground(lipgloss.Color("39")).
				Background(lipgloss.Color("236"))
	tocSelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).
			Background(lipgloss.Color("236"))

	// Shared border frame for both panes.
	paneFrame = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			Padding(0, 1)
	paneFocusBorder = lipgloss.Color("39")
	paneBlurBorder  = lipgloss.Color("240")
	paneBorderH     = paneFrame.GetHorizontalBorderSize()
	paneBorderV     = paneFrame.GetVerticalBorderSize()
	panePadH        = paneFrame.GetHorizontalPadding()
)

func headingStyle(level int) lipgloss.Style {
	switch {
	case level <= 1:
		return h1Style
	case level == 2:
		return h2Style
	default:
		return h3Style
	}
}

// ---------- Initialization ----------

func newModel(addr string) model {
	return model{addr: addr, loading: true, headings: map[int]int{}}
}

func (m model) Init() tea.Cmd {
	return func() tea.Msg { return fetch(m.addr) }
}

// ---------- Message handling ----------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.ready = true
		if !m.loading && m.err == nil {
			m.rebuild()
		}

	case fetchedMsg:
		m.loading = false
		m.addr = msg.addr
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.body = msg.body
			m.rebuild()
		}

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			return m, tea.Quit
		case "tab":
			m.focus = 1 - m.focus
		case "up", "k":
			m.moveCursor(-1)
		case "down", "j":
			m.moveCursor(1)
		case "pgup", "b":
			m.movePage(-1)
		case "pgdown", " ", "f":
			m.movePage(1)
		case "g", "home":
			m.jumpEdge(-1)
		case "G", "end":
			m.jumpEdge(1)
		case "enter":
			if m.focus == focusToc {
				m.jumpTo(m.sel)
			}
		}
	}
	return m, nil
}

// moveCursor scrolls one line in the reader (syncing the highlighted section),
// or moves the selected section in the chapter pane.
func (m *model) moveCursor(delta int) {
	switch m.focus {
	case focusContent:
		m.offset += delta
		m.clampOffset()
		m.syncSelToTop()
	case focusToc:
		if len(m.sections) == 0 {
			return
		}
		m.sel = clampInt(m.sel+delta, 0, len(m.sections)-1)
		m.jumpTo(m.sel)
	}
}

// movePage scrolls a full page in the reader, or jumps by a page of sections in the chapter pane.
func (m *model) movePage(delta int) {
	h := m.bodyH()
	switch m.focus {
	case focusContent:
		m.offset += delta * h
		m.clampOffset()
		m.syncSelToTop()
	case focusToc:
		if len(m.sections) == 0 {
			return
		}
		step := h - 1
		if step < 1 {
			step = 1
		}
		m.sel = clampInt(m.sel+delta*step, 0, len(m.sections)-1)
		m.jumpTo(m.sel)
	}
}

// jumpEdge moves to the top (g/home) or bottom (G/end) of the active pane.
func (m *model) jumpEdge(dir int) {
	switch m.focus {
	case focusContent:
		if dir < 0 {
			m.offset = 0
		} else {
			m.offset = 1 << 30
			m.clampOffset()
		}
		m.syncSelToTop()
	case focusToc:
		if len(m.sections) == 0 {
			return
		}
		if dir < 0 {
			m.sel = 0
		} else {
			m.sel = len(m.sections) - 1
		}
		m.jumpTo(m.sel)
	}
}

// ---------- Data building ----------

// rebuild recomputes all derived data after content or window size changes.
func (m *model) rebuild() {
	m.lines = strings.Split(strings.ReplaceAll(m.body, "\r\n", "\n"), "\n")
	m.sections = parseHeadings(m.lines)

	m.headings = map[int]int{}
	for i, s := range m.sections {
		m.headings[s.line] = i
	}

	// Use the first H1 as the title, otherwise fall back to the address.
	if len(m.sections) > 0 && m.sections[0].level == 1 {
		m.title = m.sections[0].title
	} else {
		m.title = m.addr
	}

	m.render = wrapLines(m.lines, m.contentW())
	m.offset = 0
	m.sel = 0
	m.tocOff = 0
	m.clampOffset()
}

// parseHeadings detects ATX-style Markdown headings (# ... ######).
func parseHeadings(lines []string) []section {
	var out []section
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "#") {
			continue
		}
		level := 0
		for level < len(t) && t[level] == '#' {
			level++
		}
		if level > 6 || (len(t) > level && t[level] != ' ') {
			continue
		}
		title := strings.TrimSpace(t[level:])
		if title == "" {
			continue
		}
		out = append(out, section{line: i, title: title, level: level})
	}
	return out
}

// wrapLines wraps text to the given display width, tracking the source line of each rendered line.
func wrapLines(lines []string, width int) []renderLine {
	if width < 20 {
		width = 20
	}
	var out []renderLine
	for i, l := range lines {
		l = strings.ReplaceAll(l, "\t", "    ")
		cur, curW := "", 0
		if runewidth.StringWidth(l) <= width {
			out = append(out, renderLine{src: i, text: l})
			continue
		}
		for _, r := range l {
			rw := runewidth.RuneWidth(r)
			if curW+rw > width {
				out = append(out, renderLine{src: i, text: cur})
				cur, curW = string(r), rw
			} else {
				cur += string(r)
				curW += rw
			}
		}
		out = append(out, renderLine{src: i, text: cur})
	}
	return out
}

// ---------- Layout helpers ----------

const gap = 2 // columns between the two panes

// paneH is the outer height of each pane, including its borders.
func (m model) paneH() int {
	h := m.h - 2 // header + footer
	if h < paneBorderV+3 {
		h = paneBorderV + 3
	}
	return h
}

// bodyH is the number of visible content lines inside each pane.
func (m model) bodyH() int { return m.paneH() - paneBorderV }

func (m model) contentOuterW() int {
	w := m.w / 2
	if min := paneBorderH + panePadH + 20; w < min {
		w = min
	}
	return w
}

func (m model) tocOuterW() int {
	w := m.w - gap - m.contentOuterW()
	if min := paneBorderH + panePadH + 8; w < min {
		w = min
	}
	return w
}

// contentBoxW and tocBoxW are the widths passed to lipgloss (padding included, borders excluded).
func (m model) contentBoxW() int { return m.contentOuterW() - paneBorderH }
func (m model) tocBoxW() int     { return m.tocOuterW() - paneBorderH }

// contentW and tocW are the usable text widths inside the borders and padding.
func (m model) contentW() int { return m.contentBoxW() - panePadH }
func (m model) tocW() int     { return m.tocBoxW() - panePadH }

func (m model) maxOffset() int {
	max := len(m.render) - m.bodyH()
	if max < 0 {
		max = 0
	}
	return max
}

func (m *model) clampOffset() {
	if m.offset > m.maxOffset() {
		m.offset = m.maxOffset()
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// selRange returns the source line range [start, end) of the selected section.
func (m model) selRange() (int, int) {
	if len(m.sections) == 0 {
		return -1, -1
	}
	start := m.sections[m.sel].line
	end := len(m.lines)
	if m.sel+1 < len(m.sections) {
		end = m.sections[m.sel+1].line
	}
	return start, end
}

// syncSelToTop keeps the highlighted section in sync with reader scrolling.
func (m *model) syncSelToTop() {
	if len(m.render) == 0 || len(m.sections) == 0 || m.offset >= len(m.render) {
		return
	}
	src := m.render[m.offset].src
	sel := 0
	for i, s := range m.sections {
		if s.line <= src {
			sel = i
		} else {
			break
		}
	}
	m.sel = sel
	m.ensureTocVisible()
}

// jumpTo scrolls the reader to the beginning of section i.
func (m *model) jumpTo(i int) {
	if i < 0 || i >= len(m.sections) || len(m.render) == 0 {
		return
	}
	start := m.sections[i].line
	for idx, rl := range m.render {
		if rl.src >= start {
			m.offset = idx
			break
		}
	}
	m.clampOffset()
	m.ensureTocVisible()
}

// ensureTocVisible keeps the selected section within the visible chapter pane area.
func (m *model) ensureTocVisible() {
	h := m.bodyH()
	if m.sel < m.tocOff {
		m.tocOff = m.sel
	}
	if m.sel >= m.tocOff+h {
		m.tocOff = m.sel - h + 1
	}
	if m.tocOff < 0 {
		m.tocOff = 0
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ---------- View ----------

func (m model) View() string {
	if !m.ready {
		return "Waiting for terminal size…"
	}
	if m.loading {
		return "Fetching: " + m.addr + " …"
	}
	if m.err != nil {
		return "Fetch failed: " + m.err.Error() + "\n\nPress q to quit."
	}

	bodyH := m.bodyH()
	body := lipgloss.JoinHorizontal(lipgloss.Top,
		m.contentView(bodyH),
		m.gapView(m.paneH()),
		m.tocView(bodyH),
	)
	return m.headerView() + "\n" + body + "\n" + m.footerView()
}

func (m model) headerView() string {
	w := m.w
	title := truncate(m.title, w-28)
	left := titleStyle.Render(title)

	// less-style scroll position
	var pos string
	max := m.maxOffset()
	switch {
	case max == 0:
		pos = "All"
	case m.offset == 0:
		pos = "Top"
	case m.offset >= max:
		pos = "Bot"
	default:
		pos = strconv.Itoa(m.offset*100/max) + "%"
	}

	focusHint := "Reader"
	if m.focus == focusToc {
		focusHint = "Chapters"
	}
	right := dimStyle.Render("[" + focusHint + "] " + pos)

	pad := w - runewidth.StringWidth(title) - runewidth.StringWidth("["+focusHint+"] "+pos)
	if pad < 1 {
		pad = 1
	}
	return left + strings.Repeat(" ", pad) + right
}

// paneView wraps pane content in the shared border, highlighting the focused pane.
func (m model) paneView(text string, w, h int, focused bool) string {
	style := paneFrame.Width(w).Height(h)
	if focused {
		style = style.BorderForeground(paneFocusBorder)
	} else {
		style = style.BorderForeground(paneBlurBorder)
	}
	return style.Render(strings.TrimSuffix(text, "\n"))
}

func (m model) gapView(h int) string {
	return lipgloss.NewStyle().Width(gap).Height(h).Render("")
}

func (m model) contentView(h int) string {
	secStart, secEnd := m.selRange()
	var b strings.Builder
	end := m.offset + h
	if end > len(m.render) {
		end = len(m.render)
	}
	for i := m.offset; i < end; i++ {
		rl := m.render[i]
		st := lipgloss.NewStyle()
		if si, ok := m.headings[rl.src]; ok {
			st = headingStyle(m.sections[si].level)
		}
		if secStart >= 0 && rl.src >= secStart && rl.src < secEnd {
			if m.focus == focusToc {
				st = hlBold.Copy().Inherit(st)
			} else {
				st = hlSoft.Copy().Inherit(st)
			}
		}
		b.WriteString(st.Render(rl.text))
		b.WriteString("\n")
	}
	return m.paneView(b.String(), m.contentBoxW(), h, m.focus == focusContent)
}

func (m model) tocView(h int) string {
	var b strings.Builder
	w := m.tocBoxW()
	if len(m.sections) == 0 {
		b.WriteString(dimStyle.Render("(No Markdown headings found)"))
	}
	avail := m.tocW() - 2 // leave room for the marker
	end := m.tocOff + h
	if end > len(m.sections) {
		end = len(m.sections)
	}
	for i := m.tocOff; i < end; i++ {
		s := m.sections[i]
		indent := strings.Repeat("  ", s.level-1)
		marker := "  "
		if i == m.sel {
			if m.focus == focusToc {
				marker = "▶ "
			} else {
				marker = "› "
			}
		}
		title := truncate(s.title, avail-runewidth.StringWidth(indent))
		line := indent + marker + title
		switch {
		case i == m.sel && m.focus == focusToc:
			line = tocSelFocusStyle.Render(line)
		case i == m.sel:
			line = tocSelStyle.Render(line)
		default:
			line = dimStyle.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return m.paneView(b.String(), w, h, m.focus == focusToc)
}

func (m model) footerView() string {
	keys := "↑/↓ Scroll · PgUp/PgDn Page · Tab Switch pane · g/G Top/Bottom · q Quit"
	if m.focus == focusToc {
		keys = "↑/↓ Select chapter · PgUp/PgDn Page · Enter Go to chapter · Tab Switch pane · q Quit"
	}
	return dimStyle.Render(keys)
}

// ---------- Utilities ----------

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= w {
		return s
	}
	return runewidth.Truncate(s, w-1, "…")
}
