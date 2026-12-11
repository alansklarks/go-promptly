package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// paletteMaxWidth is the command palette's preferred total width, horizontal
// padding included. The dialog shrinks to fit narrower screens.
const paletteMaxWidth = 56

// paletteSearchPlaceholder is the hint shown in the search line while the
// filter is empty.
const paletteSearchPlaceholder = "Search commands"

// paletteEscHint is the key hint drawn at the right edge of the palette's
// search line. It marks the esc-to-close affordance and is itself a click
// target: clicking it closes the dialog (see paletteEscHintHit).
const paletteEscHint = "esc"

// paletteVisibleRows is the number of command rows the list shows at once;
// longer lists scroll around the cursor.
const paletteVisibleRows = 8

// paletteBlinkMsg toggles the search line's block cursor. It is delivered on a
// fixed interval while the command palette is open; the chain stops when the
// dialog closes because the update loop no longer re-arms it.
type paletteBlinkMsg struct{}

// paletteCursorBlinkInterval is how long the search cursor stays in each blink
// phase. It is a variable so tests can speed the chain up.
var paletteCursorBlinkInterval = 530 * time.Millisecond

// blinkPaletteCursor arms the next search-cursor blink toggle.
func blinkPaletteCursor() tea.Cmd {
	return tea.Tick(paletteCursorBlinkInterval, func(time.Time) tea.Msg {
		return paletteBlinkMsg{}
	})
}

// command is one entry of the command palette.
type command struct {
	name        string
	description string
	run         func(m *Model) tea.Cmd
}

// paletteState is the command palette dialog's state. The command list is
// rebuilt whenever the palette opens, because tab-dependent entries (switch to
// chat N) reflect the current tab count.
type paletteState struct {
	open     bool
	filter   string
	cursor   int
	commands []command

	// searchCursorVisible tracks the search line's block cursor blink phase;
	// it starts on whenever the palette opens and toggles on each blink tick.
	searchCursorVisible bool
}

// togglePalette opens the command palette, or closes it when already open. It
// returns the command that arms the search cursor's blink chain when opening.
func (m *Model) togglePalette() tea.Cmd {
	if m.palette.open {
		m.closePalette()
		return nil
	}
	m.palette.open = true
	m.palette.filter = ""
	m.palette.cursor = 0
	m.palette.searchCursorVisible = true
	m.palette.commands = m.buildCommands()
	return blinkPaletteCursor()
}

// closePalette dismisses the dialog and resets its search.
func (m *Model) closePalette() {
	m.palette.open = false
	m.palette.filter = ""
	m.palette.cursor = 0
	m.palette.searchCursorVisible = true
}

// buildCommands returns the palette's entries. Tab-dependent commands are
// derived from the current session list, so the list is rebuilt each time the
// palette opens.
func (m *Model) buildCommands() []command {
	cmds := []command{
		{
			name:        "clear",
			description: "clear the conversation history",
			run: func(m *Model) tea.Cmd {
				m.activeSession().convo.Clear()
				m.refreshTranscript()
				return nil
			},
		},
		{
			name:        "quit",
			description: "exit the application",
			run: func(m *Model) tea.Cmd {
				m.cancel()
				return tea.Quit
			},
		},
		{
			name:        "new tab",
			description: "open a new chat tab",
			run:         func(m *Model) tea.Cmd { return m.addTab() },
		},
	}
	// The close-tab entry is offered with a single tab too: closing the last
	// tab resets it to the landing screen (see Model.closeTab).
	cmds = append(cmds, command{
		name:        "close tab",
		description: "close the current chat tab",
		run:         func(m *Model) tea.Cmd { return m.closeTab(m.active) },
	})
	for i := range m.sessions {
		idx := i
		cmds = append(cmds, command{
			name:        fmt.Sprintf("switch to chat %d", idx+1),
			description: "activate that chat tab",
			run: func(m *Model) tea.Cmd {
				m.switchTab(idx)
				return nil
			},
		})
	}
	return cmds
}

// filtered returns the commands matching the search filter, in list order.
// Matching is a case-insensitive substring test against both name and
// description.
func (p paletteState) filtered() []command {
	if p.filter == "" {
		return p.commands
	}
	filter := strings.ToLower(p.filter)
	var out []command
	for _, cmd := range p.commands {
		if strings.Contains(strings.ToLower(cmd.name), filter) ||
			strings.Contains(strings.ToLower(cmd.description), filter) {
			out = append(out, cmd)
		}
	}
	return out
}

// handlePaletteKey processes keys while the command palette is open. Typing
// filters the list, up/down move the selection, enter runs the selected
// command, and esc dismisses the dialog.
func (m Model) handlePaletteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.closePalette()
		return m, nil

	case tea.KeyEnter:
		filtered := m.palette.filtered()
		if len(filtered) == 0 {
			return m, nil
		}
		run := filtered[m.palette.cursor].run
		m.closePalette()
		return m, run(&m)

	case tea.KeyUp:
		if m.palette.cursor > 0 {
			m.palette.cursor--
		}
		return m, nil

	case tea.KeyDown:
		if m.palette.cursor < len(m.palette.filtered())-1 {
			m.palette.cursor++
		}
		return m, nil

	case tea.KeyRunes:
		m.palette.filter += string(msg.Runes)
		m.palette.cursor = 0
		m.palette.searchCursorVisible = true
		return m, nil

	case tea.KeySpace:
		m.palette.filter += " "
		m.palette.cursor = 0
		m.palette.searchCursorVisible = true
		return m, nil

	case tea.KeyBackspace:
		if runes := []rune(m.palette.filter); len(runes) > 0 {
			m.palette.filter = string(runes[:len(runes)-1])
			m.palette.cursor = 0
			m.palette.searchCursorVisible = true
		}
		return m, nil
	}
	return m, nil
}

// renderPaletteDialog renders the command palette's content: the search line
// at the top and the filtered command list below it. The dialog has no border;
// its content carries padding for breathing room. The returned block is centered
// over the screen by overlayPalette.
func (m Model) renderPaletteDialog() string {
	// The inner width is the space available to the content; the box adds two
	// columns of horizontal padding on each side, so its total width stays
	// within paletteMaxWidth (or the screen on narrow terminals).
	inner := max(16, min(paletteMaxWidth-4, m.width-4))
	boxWidth := inner + 4

	filtered := m.palette.filtered()

	// Search line: the blinking block cursor plus the filter text. The cursor
	// behaves like the composer textarea's and always occupies exactly one
	// cell, so the text never shifts as it blinks: while the filter is empty
	// that cell sits over the first placeholder character, and once typing
	// begins it sits just after the typed text, over a space. Visible phases
	// paint the cell as a block; hidden phases show the cell content under it.
	var search string
	if m.palette.filter == "" {
		if m.palette.searchCursorVisible {
			search = stylePaletteCursor.Render("█") +
				stylePalettePlaceholder.Render(paletteSearchPlaceholder[1:])
		} else {
			search = stylePalettePlaceholder.Render(paletteSearchPlaceholder)
		}
	} else {
		search = stylePaletteInput.Render(m.palette.filter)
		if m.palette.searchCursorVisible {
			search += stylePaletteCursor.Render("█")
		} else {
			search += " "
		}
	}
	// The esc hint sits at the right edge of the search line, inside the
	// box's horizontal padding. The gap keeps the line exactly inner cells
	// wide so the dialog never wraps.
	escHint := styleHelpKey.Render(paletteEscHint)
	gap := max(0, inner-lipgloss.Width(search)-lipgloss.Width(escHint))
	searchLine := search + strings.Repeat(" ", gap) + escHint
	var rows []string
	if len(filtered) == 0 {
		rows = append(rows, styleMuted.Render("no matching commands"))
	} else {
		// Window the list around the cursor so long lists scroll.
		visible := min(paletteVisibleRows, max(1, m.height-6))
		start := 0
		if m.palette.cursor >= visible {
			start = m.palette.cursor - visible + 1
		}
		end := min(start+visible, len(filtered))
		for i := start; i < end; i++ {
			rows = append(rows, renderPaletteRow(filtered[i], i == m.palette.cursor, inner, m.currentAgent().Accent))
		}
	}

	// A blank row separates the search line from the command list now that the
	// old underline rule is gone.
	content := strings.Join(append([]string{searchLine, ""}, rows...), "\n")

	box := lipgloss.NewStyle().
		Background(colorBg).
		Padding(1, 2).
		Width(boxWidth)
	// paintBackground re-asserts the dialog's background after every reset the
	// inner text styles emit. Without it the text spans' resets wipe the box
	// background and the dialog's text falls back to the terminal's default
	// colour, so it reads differently from the dialog itself.
	return paintBackground(box.Render(content), colorBg)
}

// paletteDialogBlock renders the dialog and reports the screen rectangle it
// occupies when centred: its left column, top row and width. overlayPalette
// centres the dialog with these numbers, and the mouse hit test derives its
// targets from the same rectangle, so a click lands exactly where the hint it
// targets is drawn.
func (m Model) paletteDialogBlock() (lines []string, left, top, width int) {
	lines = strings.Split(m.renderPaletteDialog(), "\n")
	width = 0
	for _, line := range lines {
		if w := lipgloss.Width(line); w > width {
			width = w
		}
	}
	left = max(0, (m.width-width)/2)
	top = max(0, (m.height-len(lines))/2)
	return lines, left, top, width
}

// paletteEscHintHit reports whether the screen cell (x, y) is over the esc
// hint at the right edge of the palette's search line. Clicking it closes the
// dialog, the same as pressing esc.
func (m Model) paletteEscHintHit(x, y int) bool {
	if !m.palette.open {
		return false
	}
	_, left, top, width := m.paletteDialogBlock()
	// The search line is the dialog's second row — the first is the box's top
	// padding row. The hint is right-aligned in the search line's content
	// area, inside the box's two-column horizontal padding.
	hintWidth := lipgloss.Width(styleHelpKey.Render(paletteEscHint))
	hintLeft := left + width - 2 - hintWidth
	return y == top+1 && x >= hintLeft && x < hintLeft+hintWidth
}

// renderPaletteRow draws one command row, highlighting the selection with the
// palette's blue band. The selected row opens with the same accent sliver the
// composer uses — tinted with the active agent's colour — so the highlight
// reads as an active band rather than a floating arrow. Rows are truncated to
// the dialog's inner width so the dialog never wraps.
func renderPaletteRow(cmd command, selected bool, width int, accent lipgloss.TerminalColor) string {
	var row string
	if selected {
		row = accentStyle(accent, colorPaletteSelectBg).Render("▌") +
			stylePaletteSelectedBand.Render(" ") +
			stylePaletteSelectedName.Render(cmd.name) +
			stylePaletteSelectedDesc.Render("  "+cmd.description)
	} else {
		row = styleMuted.Render("  ") +
			stylePaletteName.Render(cmd.name) +
			stylePaletteDesc.Render("  "+cmd.description)
	}
	row = ansi.Truncate(row, width, "…")
	if selected {
		// Extend the highlight band across the full row width.
		if pad := width - lipgloss.Width(row); pad > 0 {
			row += stylePaletteSelectedBand.Render(strings.Repeat(" ", pad))
		}
	}
	return row
}
