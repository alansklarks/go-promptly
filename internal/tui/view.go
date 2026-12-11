package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"go-promptly/internal/chat"
)

// labelWidth is the display width of the role labels ("tool›"), used to align
// wrapped continuation lines under labeled content.
const labelWidth = 6 // label (5) + separating space

// assistantHPadding is the horizontal breathing room around assistant content.
// It applies on both sides: the left edge of the transcript and the right edge
// of the wrapped text.
const assistantHPadding = 2

// transcriptVPadding is the blank rows kept above the first message and below
// the last line, separating the transcript content from the tabs and composer.
const transcriptVPadding = 1

// The composer and user-message boxes share a left accent glyph, flush against
// the band, plus horizontal padding around the text. The composer additionally
// pads its text vertically, so its total height is the editable line count plus
// the padding on both sides.
const (
	composerAccentWidth     = 1
	composerPadding         = 1
	composerChromeWidth     = composerAccentWidth + composerPadding*2
	composerVerticalPadding = 1
	composerTextHeight      = 3
	composerBandHeight      = composerTextHeight + composerVerticalPadding*2
)

// View renders the whole screen.
func (m Model) View() string {
	if !m.ready {
		return "\n  starting…"
	}

	// Each tab shows its landing view until its own first prompt is submitted:
	// the two-colour banner, the composer and the key hints, centred. Afterwards
	// the chat layout renders instead.
	var view string
	if m.activeSession().landing {
		view = m.renderLanding()
		// With more than one tab open the strip stays visible on the landing
		// page too, so tabs can be switched or closed from it.
		if len(m.sessions) > 1 {
			view = lipgloss.JoinVertical(lipgloss.Left, m.renderTabs(), view)
		}
	} else {
		// The tab strip is flush against the top edge; everything below it is
		// inset by styleBody so its contents keep clear of the terminal edges.
		// Each band is padded to its full width so joining them cannot expose the
		// terminal's default background.
		view = lipgloss.JoinVertical(lipgloss.Left,
			m.renderTabs(),
			m.renderBody(),
		)
	}
	if m.palette.open {
		view = m.overlayPalette(view)
	}
	return view
}

// overlayPalette paints the open command palette centered over the rendered
// view: the dialog's cells replace the cells they cover, centered both
// horizontally and vertically on the screen. Only the cells the dialog box
// occupies are replaced, so the chat behind it stays visible around the
// dialog instead of being erased by it. The centring numbers come from
// paletteDialogBlock, the same rectangle the palette's mouse hit test uses,
// so a click on the esc hint lands where it is drawn.
func (m Model) overlayPalette(view string) string {
	dialog, left, top, dw := m.paletteDialogBlock()
	base := strings.Split(view, "\n")

	for i, line := range dialog {
		row := top + i
		if row >= len(base) {
			break // the dialog is taller than the view; clip it
		}
		base[row] = spliceLine(base[row], left, dw, line)
	}
	return strings.Join(base, "\n")
}

// spliceLine replaces the display cells [start, start+width) of s with
// replacement, keeping s's cells before and after that range intact. The
// x/ansi truncation helpers are escape-sequence aware: they never split a
// sequence and carry the SGR state across the cut, so styled content on both
// sides of the dialog keeps its colours.
func spliceLine(s string, start, width int, replacement string) string {
	if width <= 0 {
		return s
	}
	if start <= 0 {
		return replacement + ansi.TruncateLeft(s, width, "")
	}
	return ansi.Truncate(s, start, "") + replacement + ansi.TruncateLeft(s, start+width, "")
}

// renderBand paints s onto a full-width background band of the given colour.
// Lines are truncated rather than wrapped so a long status or help line cannot
// grow the layout, then padded to width so the band's closing reset lands at
// the right edge. paintBackground re-asserts the colour after the child views'
// ANSI resets so the band stays solid from edge to edge.
func renderBand(s string, bg lipgloss.TerminalColor, width int) string {
	bgStyle := lipgloss.NewStyle().Background(bg)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		line = ansi.Truncate(line, width, "")
		if pad := width - lipgloss.Width(line); pad > 0 {
			line += bgStyle.Render(strings.Repeat(" ", pad))
		}
		lines[i] = line
	}
	return paintBackground(strings.Join(lines, "\n"), bg)
}

// bodyInnerWidth is the width available inside the body's horizontal inset.
func (m Model) bodyInnerWidth() int {
	return max(1, m.width-styleBody.GetHorizontalFrameSize())
}

// renderTabs draws the top row as a tab strip: one tab per chat session, an
// add-tab "+" control immediately to its right, and the backend name
// right-aligned opposite. The selected tab shares the composer's background so
// it reads as the active surface.
func (m Model) renderTabs() string {
	labels := make([]string, 0, len(m.sessions)+1)
	for i := range m.sessions {
		label := m.tabText(i)
		if i == m.active {
			labels = append(labels, styleTabActive.Render(label))
		} else {
			labels = append(labels, styleTabInactive.Render(label))
		}
	}
	labels = append(labels, styleTabAdd.Render("+"))

	left := strings.Join(labels, "")
	right := styleTabInactive.Render("backend: " + m.client.Name())
	gap := max(0, m.width-lipgloss.Width(left)-lipgloss.Width(right))
	return renderBand(left+strings.Repeat(" ", gap)+right, colorBg, m.width)
}

// tabLabel is the title of the i-th session tab.
func tabLabel(i int) string { return fmt.Sprintf("chat %d", i+1) }

// tabText returns the label surrounded by fixed-width slots. A streaming tab
// shows an indicator in the leading slot; otherwise it stays blank. The
// trailing slot is blank normally and shows the "x" affordance while the
// pointer is over the tab. Reserving fixed-width slots keeps the tab strip
// from shifting as streams start or the pointer moves, which would otherwise
// move the "+" out from under a click.
func (m Model) tabText(i int) string {
	lead := "  "
	if i >= 0 && i < len(m.sessions) && m.sessions[i].streaming {
		// The spinner frame is two cells wide, matching the blank slot, so the
		// tab keeps the same width whether or not it is streaming. Its style is
		// stripped so the tab's own active/inactive colour applies.
		lead = ansi.Strip(m.spinner.View())
	}
	label := tabLabel(i)
	if i == m.hover {
		return lead + label + " x"
	}
	return lead + label + "  "
}

// tabWidth is the display width of a tab in the current hover state.
func (m Model) tabWidth(i int) int {
	return lipgloss.Width(styleTabInactive.Render(m.tabText(i)))
}

// tabAt maps a column in the top row to a tab index, or reports that the add
// control was hit. It mirrors the left-to-right layout in renderTabs.
func (m Model) tabAt(x int) (index int, add bool) {
	pos := 0
	for i := range m.sessions {
		w := m.tabWidth(i)
		if x >= pos && x < pos+w {
			return i, false
		}
		pos += w
	}
	if w := lipgloss.Width(styleTabAdd.Render("+")); x >= pos && x < pos+w {
		return -1, true
	}
	return -1, false
}

// closeAt reports whether x is over the close affordance of the hovered tab.
// The "x" and its trailing padding form the click target. The sole tab is
// closable too: closing it resets the session to the landing screen (see
// Model.closeTab).
func (m Model) closeAt(x int) (int, bool) {
	if m.hover < 0 || m.hover >= len(m.sessions) {
		return -1, false
	}
	pos := 0
	for i := range m.sessions {
		w := m.tabWidth(i)
		if i == m.hover {
			start := pos + w - 3 // space before x, x, trailing padding
			if x >= start && x < pos+w {
				return i, true
			}
			return -1, false
		}
		pos += w
	}
	return -1, false
}

// renderFooter puts the status on the left and the key hints on the right,
// so the footer stays on a single line beneath the composer.
func (m Model) renderFooter(width int) string {
	left := m.renderStatus()
	leftW := lipgloss.Width(left)
	right := m.renderHelp(max(0, width-leftW-1))
	if right == "" {
		return left
	}
	gap := width - leftW - lipgloss.Width(right)
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

// renderBody insets the transcript, composer and footer so they keep clear of
// the terminal edges beneath the full-width tab strip. A blank band above and
// below the footer gives it equal vertical padding.
func (m Model) renderBody() string {
	w := m.bodyInnerWidth()
	parts := []string{renderBand(m.activeSession().viewport.View(), colorBg, w)}
	if menu := m.renderSlashMenu(m.bodyInnerWidth()); menu != "" {
		parts = append(parts, menu)
	}
	parts = append(parts,
		m.renderInput(),
		renderBand("", colorBg, w),
		renderBand(m.renderFooter(w), colorBg, w),
		renderBand("", colorBg, w),
	)
	return styleBody.Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}

// renderSlashMenu draws the slash-command menu: above the composer in the chat
// layout, and over the banner on the landing view (where it replaces the
// banner's rows, see landingTitleBlock). It reuses the composer's band, accent
// and padding so it reads as part of the input surface: the highlighted entry
// carries the accent sliver on the left while every row shares the input
// background. width is the band width the menu is drawn at: the chat layout
// passes the body width, the landing view the landing composer band width.
func (m Model) renderSlashMenu(width int) string {
	// Draw the menu only while it is open: the same predicate the layout uses
	// to reserve its rows. Deciding from the filter alone would keep drawing
	// the menu after esc dismisses it (or while the transcript has focus),
	// making the view taller than the window.
	if !m.slashMenuOpen() {
		return ""
	}
	matches := m.filteredSlashCommands()

	cursor := m.slash.cursor
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(matches) {
		cursor = len(matches) - 1
	}

	// Window the list around the cursor so long lists scroll.
	visible := min(len(matches), slashMenuVisibleRows)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 1
	}
	end := min(start+visible, len(matches))

	pad := strings.Repeat(" ", composerPadding)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		cmd := matches[i]
		accent := " "
		nameStyle := styleSlashName
		descStyle := styleSlashDesc
		if i == cursor {
			accent = "▌"
			nameStyle = styleSlashSelectedName
			descStyle = styleSlashSelectedDesc
		}
		line := accentStyle(m.currentAgent().Accent, colorInputBg).Render(accent) +
			styleComposerBand.Render(pad+nameStyle.Render(cmd.name)+
				descStyle.Render("  "+cmd.description)+pad)
		rows = append(rows, line)
	}
	return renderBand(strings.Join(rows, "\n"), colorInputBg, width)
}

// renderComposer draws the composer at the given total band width: the left
// accent glyph column, the textarea's lines banded in the composer colour, and
// the band painted edge to edge. The chat layout and the landing view share it;
// only the width and the placeholder differ (see below).
func (m Model) renderComposer(bandWidth int) string {
	// The landing composer carries a placeholder hint while empty; the chat
	// composer does not. Derive the field from the active session's landing
	// state here — the single point both layouts render through — so the hint
	// appears on the landing view and disappears with the first submit, with
	// no state to keep in sync. The textarea itself only draws the placeholder
	// while its value is empty.
	m.input.Placeholder = ""
	if m.activeSession().landing {
		m.input.Placeholder = landingComposerPlaceholder
	}

	// The accent sits flush against the composer band: its cell carries the
	// band colour so only the glyph itself is visible, with no black column
	// between the accent and the textarea.
	accent := " "
	if m.focusInput {
		accent = "▌"
	}
	lead := accentStyle(m.currentAgent().Accent, colorInputBg).Render(accent)
	// Repeat the accent lead on every composer line so the accent runs down the
	// full height while the band starts to its right.
	lines := strings.Split(m.input.View(), "\n")
	for i, line := range lines {
		lines[i] = lead + styleComposerBand.Render(line)
	}
	return renderBand(strings.Join(lines, "\n"), colorInputBg, bandWidth)
}

// renderInput draws the chat layout's composer, filling the body width.
func (m Model) renderInput() string {
	return m.renderComposer(m.bodyInnerWidth())
}

func (m Model) renderStatus() string {
	s := m.activeSession()
	switch {
	case s.streaming:
		// The streaming status carries the "esc interrupt" command legend to
		// the right of the animated indicator, styled like the footer's other
		// key hints: the key in the help-key style, its action in the help
		// description style, separated by the same double space.
		return m.spinner.View() + " streaming…  " +
			styleHelpKey.Render("esc") + " " + styleHelpDesc.Render("interrupt")
	case s.errText != "":
		return styleError.Render("error: " + s.errText)
	default:
		// The idle status is the workspace label — the same cwd:branch stamp
		// as the landing screen's bottom-left corner (see landing.go).
		return styleMuted.Render(workspaceLabel())
	}
}

// renderHelp builds the key hints that fit within maxWidth, in list order.
// Hints are dropped from the end when maxWidth cannot hold them all, so the
// footer never wraps onto a second line.
func (m Model) renderHelp(maxWidth int) string {
	keys := []struct{ key, desc string }{
		{"shift+tab", "agents"},
		{"ctrl+p", "commands"},
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		part := styleHelpKey.Render(k.key) + " " + styleHelpDesc.Render(k.desc)
		if maxWidth > 0 {
			candidate := append(append([]string{}, parts...), part)
			if lipgloss.Width(strings.Join(candidate, "  ")) > maxWidth {
				break
			}
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "  ")
}

// renderTranscript renders the conversation history for the viewport.
// spinner is the current frame of the streaming indicator, shown beneath the
// latest message while streaming. width is the terminal width in columns.
// accent is the active agent's accent colour (see agents.go), painted on the
// user turns' left accent.
func renderTranscript(convo *chat.Conversation, streaming bool, spinner string, width int, accent lipgloss.TerminalColor) string {
	msgs := convo.Messages()
	if len(msgs) == 0 {
		return ""
	}

	contentWidth := max(20, width-labelWidth-assistantHPadding*2)
	wrap := lipgloss.NewStyle().Width(contentWidth)
	assistantWrap := lipgloss.NewStyle().Width(max(20, width-assistantHPadding*2))

	var blocks []string
	for i, msg := range msgs {
		cursor := i == len(msgs)-1 && streaming
		var lines []string
		if msg.Role == chat.RoleUser {
			// User turns reuse the composer's box: band background and left
			// accent, so the "you ›" label is redundant.
			lines = renderUserMessage(msg, width, cursor, accent)
		} else if msg.Role == chat.RoleAssistant {
			lines = renderMessage(msg, assistantWrap, cursor)
		} else {
			lines = renderMessage(msg, wrap, cursor)
		}
		blocks = append(blocks, lines...)
		if i < len(msgs)-1 {
			blocks = append(blocks, "")
		}
	}

	// The streaming indicator hangs beneath the latest message, aligned with
	// assistant text: same inset as the AI responses and no role label. It
	// scrolls with the transcript rather than being pinned to the bottom.
	if streaming {
		indent := strings.Repeat(" ", assistantHPadding)
		blocks = append(blocks, indent+spinner+" streaming…")
	}

	// Keep the first message clear of the tab strip and the last line clear of
	// the composer, including while the transcript is scrolled to an edge.
	padded := make([]string, 0, len(blocks)+transcriptVPadding*2)
	for range transcriptVPadding {
		padded = append(padded, "")
	}
	padded = append(padded, blocks...)
	for range transcriptVPadding {
		padded = append(padded, "")
	}
	return strings.Join(padded, "\n")
}

// renderUserMessage draws a user turn as the same band the composer uses: a
// flush left accent tinted with the active agent's colour, the input
// background, and the same vertical and horizontal padding the textarea gets.
// The band spans the transcript width so it reads as a box.
func renderUserMessage(msg chat.Message, width int, streamingCursor bool, accent lipgloss.TerminalColor) []string {
	contentWidth := max(1, width-composerChromeWidth)
	wrap := lipgloss.NewStyle().Width(contentWidth)
	content := renderContent(msg, wrap, streamingCursor)

	accentGlyph := accentStyle(accent, colorInputBg).Render("▌")
	pad := strings.Repeat(" ", composerPadding)
	blank := accentGlyph + styleComposerBand.Render(pad+pad)
	lines := make([]string, 0, len(content)+composerVerticalPadding*2)
	for range composerVerticalPadding {
		lines = append(lines, blank)
	}
	for _, line := range content {
		lines = append(lines, accentGlyph+styleComposerBand.Render(pad+line+pad))
	}
	for range composerVerticalPadding {
		lines = append(lines, blank)
	}
	return strings.Split(renderBand(strings.Join(lines, "\n"), colorInputBg, width), "\n")
}

// renderMessage renders one non-user message as aligned lines. Assistant
// messages have no role label and are inset by the same horizontal padding on
// both sides; labeled roles (e.g. tool) get their label on the first line and a
// hanging indent on the rest.
func renderMessage(msg chat.Message, wrap lipgloss.Style, streamingCursor bool) []string {
	content := renderContent(msg, wrap, streamingCursor)

	pad := strings.Repeat(" ", assistantHPadding)
	label := labelFor(msg.Role)
	if label == "" {
		out := make([]string, len(content))
		for i, line := range content {
			out[i] = pad + line
		}
		return out
	}

	indent := strings.Repeat(" ", labelWidth+assistantHPadding)
	out := make([]string, len(content))
	out[0] = label + " " + pad + content[0]
	for i := 1; i < len(content); i++ {
		out[i] = indent + content[i]
	}
	return out
}

// renderContent renders a message's blocks into wrapped lines, applying the
// streaming cursor to the trailing text.
func renderContent(msg chat.Message, wrap lipgloss.Style, streamingCursor bool) []string {
	var content []string
	for _, b := range msg.Blocks {
		switch b := b.(type) {
		case chat.TextBlock:
			text := b.Text
			if streamingCursor {
				text += "▍"
			}
			if strings.TrimSpace(text) == "" {
				content = append(content, styleMuted.Render("…"))
				continue
			}
			content = append(content, strings.Split(wrap.Render(text), "\n")...)
		case chat.ToolCallBlock:
			content = append(content, strings.Split(renderToolCall(b), "\n")...)
		case chat.ToolResultBlock:
			content = append(content, strings.Split(renderToolResult(b), "\n")...)
		}
	}
	if len(content) == 0 {
		content = []string{styleMuted.Render("…")}
	}
	return content
}

func labelFor(role chat.Role) string {
	switch role {
	case chat.RoleAssistant:
		// Assistant turns are unlabelled; their content starts at the
		// transcript's horizontal padding.
		return ""
	case chat.RoleTool:
		return styleToolLabel.Render("tool›")
	default:
		return styleMuted.Render(string(role) + "›")
	}
}

// renderToolCall draws a bordered box for a model-requested tool call.
func renderToolCall(tc chat.ToolCallBlock) string {
	input := tc.Input
	if input == "" {
		input = "{}"
	}
	header := styleToolLabel.Render("⚙ "+tc.Name) +
		styleMuted.Render(" call "+shortID(tc.ID))
	return styleToolBox.Render(header + "\n" + styleMuted.Render(input))
}

// renderToolResult draws the outcome line for a tool call.
func renderToolResult(tr chat.ToolResultBlock) string {
	out := tr.Output
	if out == "" {
		out = "(no output)"
	}
	if tr.IsError {
		out = styleError.Render(out)
	}
	return styleMuted.Render("→ result of " + tr.Name + ": " + out)
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12] + "…"
	}
	return id
}
