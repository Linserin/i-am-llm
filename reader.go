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

// renderLine is a wrapped display line; src points back to the source line for
// highlighting, and start is the rune offset of this segment within that line
// (used to position Markdown link spans).
type renderLine struct {
	src   int
	start int
	text  string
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

	links       []link        // Markdown links in document order
	linksByLine map[int][]int // source line -> indices into links
	lineStarts  map[int]int   // source line -> first display line index
	focusLink   int           // focused link index (-1 = none)
	note        string        // transient status message shown in the footer

	sel    int // currently selected section
	tocOff int // chapter pane scroll offset
	offset int // reader scroll offset (rendered lines)
	focus  int // active pane (toggled with Tab)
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

	// Markdown link styling; the focused link stands out while the reader pane has focus.
	linkStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("39")).Underline(true)
	linkFocusStyle = lipgloss.NewStyle().Bold(true).
			Foreground(lipgloss.Color("86")).
			Background(lipgloss.Color("237")).
			Underline(true)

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
	return model{addr: addr, loading: true, focusLink: -1, headings: map[int]int{}}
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
		if msg.err != nil {
			if m.body == "" {
				m.err = msg.err
			} else {
				// Navigation fetch failed; keep the current document on screen.
				m.note = "Open failed: " + msg.err.Error()
			}
		} else {
			m.addr = msg.addr
			m.body = msg.body
			m.rebuild()
		}

	case tea.KeyMsg:
		m.note = ""
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			return m, tea.Quit
		case "tab":
			m.focus = 1 - m.focus
		case "up", "k":
			m.moveCursor(-1)
		case "down", "j":
			m.moveCursor(1)
		case "left":
			if m.focus == focusContent {
				m.moveLinkFocus(-1)
			}
		case "right":
			if m.focus == focusContent {
				m.moveLinkFocus(1)
			}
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
			} else if m.focusLink >= 0 && m.focusLink < len(m.links) {
				target := resolveLink(m.addr, m.links[m.focusLink].url)
				if target == "" {
					m.note = "Cannot open: " + m.links[m.focusLink].url
				} else {
					m.loading = true
					return m, func() tea.Msg { return fetch(target) }
				}
			} else {
				m.note = "No link focused (press left/right first)"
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

// ---------- Link navigation ----------

// moveLinkFocus moves link focus by delta. When nothing is focused yet, it
// starts from the visible page and keeps searching forward/backward through
// the whole document, scrolling as needed.
func (m *model) moveLinkFocus(delta int) {
	if len(m.links) == 0 || len(m.render) == 0 {
		return
	}
	if m.focusLink < 0 {
		found := -1
		if delta > 0 {
			// First link at or after the top of the visible page.
			top := m.render[min(m.offset, len(m.render)-1)]
			for i, l := range m.links {
				if l.line > top.src || (l.line == top.src && l.start >= top.start) {
					found = i
					break
				}
			}
		} else {
			// Last link at or before the bottom of the visible page.
			bot := m.render[min(m.offset+m.bodyH()-1, len(m.render)-1)]
			botEnd := bot.start + len([]rune(bot.text)) - 1
			for i := len(m.links) - 1; i >= 0; i-- {
				l := m.links[i]
				if l.line < bot.src || (l.line == bot.src && l.start <= botEnd) {
					found = i
					break
				}
			}
		}
		if found < 0 {
			m.note = "No more links"
			return
		}
		m.focusLink = found
	} else {
		target := m.focusLink + delta
		if target < 0 || target >= len(m.links) {
			m.note = "No more links"
			return
		}
		m.focusLink = target
	}
	m.ensureLinkVisible()
}

// ensureLinkVisible scrolls the reader so the focused link is on screen.
func (m *model) ensureLinkVisible() {
	if m.focusLink < 0 || m.focusLink >= len(m.links) || len(m.render) == 0 {
		return
	}
	l := m.links[m.focusLink]
	idx := m.renderIndexOf(l.line, l.start)
	if idx < 0 {
		return
	}
	if idx < m.offset {
		m.offset = idx
	}
	if idx >= m.offset+m.bodyH() {
		m.offset = idx - m.bodyH() + 1
	}
	m.clampOffset()
	m.syncSelToTop()
}

// renderIndexOf finds the first display line that covers the given rune offset
// on a source line.
func (m model) renderIndexOf(line, start int) int {
	lo, ok := m.lineStarts[line]
	if !ok {
		return -1
	}
	last := -1
	for i := lo; i < len(m.render) && m.render[i].src == line; i++ {
		rl := m.render[i]
		last = i
		if start < rl.start+len([]rune(rl.text)) {
			return i
		}
	}
	return last
}

// ---------- Data building ----------

// rebuild recomputes all derived data after content or window size changes.
func (m *model) rebuild() {
	m.lines = strings.Split(strings.ReplaceAll(m.body, "\r\n", "\n"), "\n")
	for i := range m.lines {
		m.lines[i] = strings.ReplaceAll(m.lines[i], "\t", "    ")
	}
	m.sections = parseHeadings(m.lines)
	m.links = parseLinks(m.lines)

	m.headings = map[int]int{}
	for i, s := range m.sections {
		m.headings[s.line] = i
	}
	m.linksByLine = map[int][]int{}
	for i, l := range m.links {
		m.linksByLine[l.line] = append(m.linksByLine[l.line], i)
	}

	// Use the first H1 as the title, otherwise fall back to the address.
	if len(m.sections) > 0 && m.sections[0].level == 1 {
		m.title = m.sections[0].title
	} else {
		m.title = m.addr
	}

	m.render = wrapLines(m.lines, m.contentW())
	m.lineStarts = map[int]int{}
	for i, rl := range m.render {
		if _, ok := m.lineStarts[rl.src]; !ok {
			m.lineStarts[rl.src] = i
		}
	}

	m.offset = 0
	m.sel = 0
	m.tocOff = 0
	m.focusLink = -1
	m.note = ""
	m.clampOffset()
}

// wrapLines wraps text to the given display width, tracking the source line
// and rune offset of each rendered segment.
func wrapLines(lines []string, width int) []renderLine {
	if width < 20 {
		width = 20
	}
	var out []renderLine
	for i, l := range lines {
		cur, curW, start := "", 0, 0
		if runewidth.StringWidth(l) <= width {
			out = append(out, renderLine{src: i, start: 0, text: l})
			continue
		}
		runeIdx := 0
		for _, r := range l {
			rw := runewidth.RuneWidth(r)
			if curW+rw > width {
				out = append(out, renderLine{src: i, start: start, text: cur})
				cur, curW = string(r), rw
				start = runeIdx
			} else {
				cur += string(r)
				curW += rw
			}
			runeIdx++
		}
		out = append(out, renderLine{src: i, start: start, text: cur})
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
		b.WriteString(m.renderSegments(rl, st))
		b.WriteString("\n")
	}
	return m.paneView(b.String(), m.contentBoxW(), h, m.focus == focusContent)
}

// renderSegments renders one display line, styling Markdown link spans on top
// of the base style. The focused link gets the strongest styling.
func (m model) renderSegments(rl renderLine, base lipgloss.Style) string {
	runes := []rune(rl.text)
	idxs := m.linksByLine[rl.src]
	if len(idxs) == 0 {
		return base.Render(rl.text)
	}
	var out strings.Builder
	pos := 0
	for _, i := range idxs {
		l := m.links[i]
		cs, ce := l.start-rl.start, l.end-rl.start
		if cs < 0 {
			cs = 0
		}
		if ce > len(runes) {
			ce = len(runes)
		}
		if cs < pos {
			cs = pos
		}
		if ce <= cs {
			continue
		}
		if cs > pos {
			out.WriteString(base.Render(string(runes[pos:cs])))
		}
		st := linkStyle.Copy().Inherit(base)
		if m.focus == focusContent && m.focusLink == i {
			st = linkFocusStyle.Copy().Inherit(base)
		}
		out.WriteString(st.Render(string(runes[cs:ce])))
		pos = ce
	}
	if pos < len(runes) {
		out.WriteString(base.Render(string(runes[pos:])))
	}
	return out.String()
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
	if m.note != "" {
		return dimStyle.Render(m.note)
	}
	if m.focus == focusContent && m.focusLink >= 0 && m.focusLink < len(m.links) {
		u := truncate(m.links[m.focusLink].url, m.w-24)
		return dimStyle.Render("Enter Open: " + u + " · ←/→ Link · Tab Pane · q Quit")
	}
	keys := "←/→ Link · Enter Open · ↑/↓ Scroll · PgUp/PgDn Page · Tab Pane · q Quit"
	if m.focus == focusToc {
		keys = "↑/↓ Select chapter · PgUp/PgDn Page · Enter Jump · Tab Pane · q Quit"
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
