package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"go-promptly/internal/chat"
)

// TestCtrlPOpensAndClosesPalette verifies ctrl+p toggles the command palette.
func TestCtrlPOpensAndClosesPalette(t *testing.T) {
	m := newTestModel()
	if m.palette.open {
		t.Fatal("palette starts open")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.open {
		t.Fatal("ctrl+p did not open the palette")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.palette.open {
		t.Error("ctrl+p did not close the palette")
	}
}

// TestPaletteListsCommands verifies the open dialog shows the available
// commands, including tab commands that depend on the tab count.
func TestPaletteListsCommands(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT}) // second tab
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	plain := ansiEscape.ReplaceAllString(m.View(), "")
	for _, want := range []string{"clear", "quit", "new tab", "close tab", "switch to chat 1", "switch to chat 2"} {
		if !strings.Contains(plain, want) {
			t.Errorf("palette view missing %q", want)
		}
	}
}

// TestPaletteTypingFilters verifies typed runes filter the command list and
// backspace removes them; the composer never sees the keys.
func TestPaletteTypingFilters(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT}) // close tab becomes available
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	m = typeRunes(m, "clos")
	filtered := m.palette.filtered()
	if len(filtered) != 1 || filtered[0].name != "close tab" {
		t.Fatalf("filter %q matched %d commands, want just close tab", m.palette.filter, len(filtered))
	}
	if m.input.Value() != "" {
		t.Errorf("composer received keys while palette open: %q", m.input.Value())
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if got := m.palette.filter; got != "clo" {
		t.Errorf("backspace left filter %q, want %q", got, "clo")
	}
}

// TestPaletteEscCloses verifies esc dismisses the dialog.
func TestPaletteEscCloses(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.palette.open {
		t.Error("esc did not close the palette")
	}
	if m.palette.filter != "" {
		t.Errorf("filter not reset after close: %q", m.palette.filter)
	}
}

// TestPaletteClickEscHintCloses verifies the esc hint at the right edge of the
// palette's search line is a click target: clicking it closes the dialog, the
// same as pressing esc. Clicks elsewhere in the dialog are ignored.
func TestPaletteClickEscHintCloses(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.open {
		t.Fatal("ctrl+p did not open the palette")
	}

	// The hint sits at the right edge of the search line: the dialog's second
	// row (the first is the box's top padding row), its last content cells
	// before the box's two-column horizontal padding.
	_, left, top, width := m.paletteDialogBlock()
	hintY := top + 1
	hintX := left + width - 3 // any cell of the three-cell hint

	m, _ = upd(m, tea.MouseMsg{
		X:      hintX,
		Y:      hintY,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if m.palette.open {
		t.Error("clicking the esc hint did not close the palette")
	}

	// Clicks elsewhere in the dialog are ignored: the dialog stays open.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.open {
		t.Fatal("ctrl+p did not reopen the palette")
	}
	for _, pos := range [][2]int{
		{left + 2, hintY},           // the search line's first content cell
		{left + width - 2, hintY},   // the box padding right of the hint
		{left + 2, top},             // the box's top padding row
		{left + 2, top + 2},         // a command row
		{left + width - 3, top + 2}, // a command row's right edge
	} {
		m, _ = upd(m, tea.MouseMsg{
			X:      pos[0],
			Y:      pos[1],
			Action: tea.MouseActionPress,
			Button: tea.MouseButtonLeft,
		})
		if !m.palette.open {
			t.Errorf("click at (%d, %d) closed the palette", pos[0], pos[1])
		}
	}
}

// TestPaletteEnterRunsCommand verifies enter runs the selected command and
// closes the dialog. Filtering for "quit" and pressing enter must quit.
func TestPaletteEnterRunsCommand(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	m = typeRunes(m, "quit")

	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on quit did not return a command")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("quit command produced %T, want tea.QuitMsg", msg)
	}
	if m.palette.open {
		t.Error("palette still open after running a command")
	}
}

// TestPaletteEnterOnEmptyFilterIsNoop verifies enter with no matches does
// nothing.
func TestPaletteEnterOnEmptyFilterIsNoop(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	m = typeRunes(m, "zzzzz")
	if len(m.palette.filtered()) != 0 {
		t.Fatalf("filter matched %d commands, want none", len(m.palette.filtered()))
	}

	before := m.activeSession().convo.Len()
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Error("enter with no matches returned a command")
	}
	if m.activeSession().convo.Len() != before {
		t.Error("enter with no matches changed state")
	}
	if !m.palette.open {
		t.Error("enter with no matches closed the palette")
	}
}

// TestPaletteNavigation verifies up/down move the selection and clamp at the
// ends of the filtered list.
func TestPaletteNavigation(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.palette.cursor != 0 {
		t.Fatalf("initial cursor = %d, want 0", m.palette.cursor)
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyDown})
	if m.palette.cursor != 1 {
		t.Errorf("cursor after down = %d, want 1", m.palette.cursor)
	}
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.palette.cursor != 0 {
		t.Errorf("cursor after up = %d, want 0", m.palette.cursor)
	}
	// Clamps at the top.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.palette.cursor != 0 {
		t.Errorf("cursor clamped wrong at top: %d", m.palette.cursor)
	}

	// Typing resets the cursor to the first match.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyDown})
	m = typeRunes(m, "new")
	if m.palette.cursor != 0 {
		t.Errorf("cursor after filtering = %d, want 0", m.palette.cursor)
	}
	if got := len(m.palette.filtered()); got != 1 {
		t.Errorf("filter %q matched %d commands, want 1", m.palette.filter, got)
	}
}

// TestPaletteClearCommandRuns verifies the clear command empties the history.
func TestPaletteClearCommandRuns(t *testing.T) {
	m := newTestModel()
	m = typeRunes(m, "hello")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.activeSession().convo.Len() == 0 {
		t.Fatal("expected history before clear")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	m = typeRunes(m, "clear")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Errorf("history after clear command = %d, want 0", got)
	}
}

// TestPaletteDialogIsCentered verifies the dialog renders without a border and
// is centered over the screen.
func TestPaletteDialogIsCentered(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")

	// The borderless dialog is located by its search line, which must appear
	// somewhere in the middle band of the screen, not at the very top or
	// bottom. The cursor opens over the first placeholder character, so the
	// hint is matched from its second character on.
	searchRow := -1
	for i, line := range lines {
		if strings.Contains(line, paletteSearchPlaceholder[1:]) {
			searchRow = i
			break
		}
	}
	if searchRow < 0 {
		t.Fatalf("palette search line not found in view:\n%s", plain)
	}
	if searchRow <= 0 || searchRow >= len(lines)-1 {
		t.Errorf("palette is not centered vertically (search line on row %d of %d)", searchRow, len(lines))
	}

	// No border glyphs remain anywhere in the view.
	if strings.Contains(plain, "╭") || strings.Contains(plain, "╰") {
		t.Error("palette still renders a border")
	}

	// The search line carries the blinking cursor block over the first
	// placeholder character (when visible), the rest of the hint trailing it,
	// behind the horizontal padding. The row may also hold content from behind
	// the dialog to its left — the landing banner is wider than the dialog, so
	// its edges stay visible around it (see overlayPalette) — so the cursor is
	// checked as adjacent to the hint within the row, not as the row's first
	// cells.
	if !strings.Contains(lines[searchRow], "█"+paletteSearchPlaceholder[1:]) {
		t.Errorf("search line does not carry the cursor over the placeholder: %q", lines[searchRow])
	}
}

// TestPaletteDialogFloatsOverChat verifies the command palette is drawn as a
// dialog over the chat rather than replacing the rows behind it: the chat
// content in the rows the dialog covers stays visible outside the dialog.
func TestPaletteDialogFloatsOverChat(t *testing.T) {
	m := newTestModelInChat()
	// Seed the transcript so the rows behind the dialog have content.
	for i := range 40 {
		m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
			chat.TextBlock{Text: fmt.Sprintf("zz%02d", i)},
		}})
	}
	m.refreshTranscript()

	base := strings.Split(ansiEscape.ReplaceAllString(m.View(), ""), "\n")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	over := strings.Split(ansiEscape.ReplaceAllString(m.View(), ""), "\n")

	if len(over) != len(base) {
		t.Fatalf("row count changed: base %d, overlay %d", len(base), len(over))
	}

	// The borderless dialog is centered on the screen, so its horizontal span
	// follows from its own rendered width.
	dw := 0
	for _, line := range strings.Split(ansiEscape.ReplaceAllString(m.renderPaletteDialog(), ""), "\n") {
		if w := lipgloss.Width(line); w > dw {
			dw = w
		}
	}
	spanLeft := max(0, (m.width-dw)/2)
	spanRight := spanLeft + dw

	// Every row the dialog covers keeps the chat content outside the dialog.
	covered := 0
	for i := range over {
		if over[i] == base[i] {
			continue
		}
		covered++
		o, b := []rune(over[i]), []rune(base[i])
		if string(o[:spanLeft]) != string(b[:spanLeft]) {
			t.Errorf("row %d: chat left of the dialog was altered:\n got %q\nwant %q",
				i, string(o[:spanLeft]), string(b[:spanLeft]))
		}
		if string(o[spanRight:]) != string(b[spanRight:]) {
			t.Errorf("row %d: chat right of the dialog was altered:\n got %q\nwant %q",
				i, string(o[spanRight:]), string(b[spanRight:]))
		}
	}
	if covered == 0 {
		t.Fatal("the dialog covered no rows")
	}
}

// TestPaletteDialogHasContentPadding verifies the dialog keeps its horizontal
// padding around the content: every render row fills the preferred width, and
// the content itself starts two columns in and stops two columns short of the
// edge.
func TestPaletteDialogHasContentPadding(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	lines := strings.Split(m.renderPaletteDialog(), "\n")
	for i, line := range lines {
		if got := lipgloss.Width(line); got != paletteMaxWidth {
			t.Errorf("dialog row %d width = %d, want %d", i, got, paletteMaxWidth)
		}
	}

	plain := ansiEscape.ReplaceAllString(lines[1], "")
	if !strings.HasPrefix(plain, "  "+"█"+paletteSearchPlaceholder[1:]) {
		t.Errorf("search line is not inset by the left padding: %q", plain)
	}
	if trailing := len(plain) - len(strings.TrimRight(plain, " ")); trailing < 2 {
		t.Errorf("search line keeps only %d trailing cell(s), want at least 2: %q", trailing, plain)
	}
}

// TestPaletteSelectedRowIsOneLineWithAccent verifies the highlighted command
// stays on a single line and is led by the composer-style accent sliver rather
// than a multi-line arrow, and that the old search underline is gone.
func TestPaletteSelectedRowIsOneLineWithAccent(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	plain := ansiEscape.ReplaceAllString(m.renderPaletteDialog(), "")
	if strings.Contains(plain, "▸") {
		t.Errorf("selected row still uses the arrow prefix:\n%s", plain)
	}
	if strings.Contains(plain, "─") {
		t.Errorf("search section still has an underline rule:\n%s", plain)
	}
	if !strings.Contains(plain, "▌ clear  clear the conversation history") {
		t.Errorf("selected row is not a single accented line:\n%s", plain)
	}
	for _, line := range strings.Split(plain, "\n") {
		if strings.TrimSpace(line) == "▌" {
			t.Errorf("accent sliver was split onto its own line:\n%s", plain)
		}
	}
}

// TestPaletteDialogTextBackgroundMatchesDialog verifies the command palette's
// text shares the dialog's own background: every reset the inner text styles
// emit is immediately followed by the dialog background being re-applied, so
// no text cell falls back to the terminal's default colour and reads as a
// different background from the dialog itself. The selection band keeps its own
// background.
func TestPaletteDialogTextBackgroundMatchesDialog(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
		out := m.renderPaletteDialog()

		bg := backgroundSeq(colorBg)
		if bg == "" {
			t.Fatal("no background sequence for colorBg")
		}
		if !strings.HasSuffix(out, "\x1b[0m") {
			t.Error("dialog does not end with a reset")
		}
		// Every reset inside the dialog is followed by the dialog background
		// being re-applied (an empty part means the next cell is another
		// reset, whose own follower is checked in turn).
		parts := strings.Split(out, "\x1b[0m")
		for i, part := range parts[1:] {
			if part == "" {
				continue
			}
			if !strings.HasPrefix(part, bg) {
				t.Errorf("reset %d: text after a reset does not carry the dialog background: %q",
					i, part[:min(len(part), 40)])
			}
		}
		// The selection band keeps its own background; re-asserting the dialog
		// background must not have painted over it.
		if !strings.Contains(out, backgroundSeq(colorPaletteSelectBg)) {
			t.Error("the selection band background is gone")
		}
	})
}

// TestPaletteSearchCursorPlacement verifies the block cursor behaves like the
// composer textarea's: while the filter is empty it overlays the first
// placeholder character, and once typing begins it sits just after the typed
// text. Either way it occupies a single cell, so it never adds or removes
// width from the line.
func TestPaletteSearchCursorPlacement(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})

	// Empty filter: the cursor overlays the first placeholder character and
	// the rest of the hint trails it.
	plain := ansiEscape.ReplaceAllString(m.renderPaletteDialog(), "")
	if !strings.Contains(plain, "█"+paletteSearchPlaceholder[1:]) {
		t.Errorf("cursor should overlay the first placeholder character:\n%s", plain)
	}

	// Typed filter: the cursor trails the text, as in any input field.
	m = typeRunes(m, "cl")
	plain = ansiEscape.ReplaceAllString(m.renderPaletteDialog(), "")
	if !strings.Contains(plain, "cl█") {
		t.Errorf("cursor should trail the typed text:\n%s", plain)
	}
}

// TestPaletteSearchCursorBlinksInPlace verifies the search cursor blinks in
// place, like the composer textarea's: across blink phases the search line
// keeps a constant width and the text ahead of the cursor never moves, for an
// empty filter and a typed one alike. The line always ends with the esc hint
// at its right edge, so that hint is part of the expected content below.
func TestPaletteSearchCursorBlinksInPlace(t *testing.T) {
	// The dialog box carries one row of top padding, so the search line is
	// the second rendered row.
	searchLine := func(m Model) string {
		lines := strings.Split(m.renderPaletteDialog(), "\n")
		if len(lines) < 2 {
			t.Fatal("dialog shorter than expected")
		}
		return ansiEscape.ReplaceAllString(lines[1], "")
	}

	for _, filter := range []string{"", "cl"} {
		m := newTestModel()
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
		if filter != "" {
			m = typeRunes(m, filter)
		}

		// The search line fills the dialog's inner width: the search text,
		// a gap of spaces, then the right-aligned esc hint. The gap keeps
		// the line's width constant across blink phases.
		inner := max(16, min(paletteMaxWidth-4, m.width-4))
		gap := func(textWidth int) string {
			return strings.Repeat(" ", inner-textWidth-len(paletteEscHint))
		}

		m.palette.searchCursorVisible = true
		vis := strings.Trim(searchLine(m), " ")
		m.palette.searchCursorVisible = false
		hidden := strings.Trim(searchLine(m), " ")

		if filter == "" {
			// The cursor overlays the first placeholder cell; the hint keeps
			// its column and the line keeps its width across the blink.
			if vis != "█"+paletteSearchPlaceholder[1:]+gap(1+len(paletteSearchPlaceholder[1:]))+paletteEscHint {
				t.Errorf("filter %q: visible phase = %q, want cursor over the first placeholder cell",
					filter, vis)
			}
			if hidden != paletteSearchPlaceholder+gap(len(paletteSearchPlaceholder))+paletteEscHint {
				t.Errorf("filter %q: hidden phase = %q, want the full placeholder unshifted",
					filter, hidden)
			}
		} else {
			// The cursor cell trails the typed text; the text keeps its
			// column and the line keeps its width across the blink.
			if vis != filter+"█"+gap(len([]rune(filter))+1)+paletteEscHint {
				t.Errorf("filter %q: visible phase = %q, want cursor directly after the text",
					filter, vis)
			}
			if hidden != filter+gap(len([]rune(filter)))+paletteEscHint {
				t.Errorf("filter %q: hidden phase = %q, want the typed text unshifted",
					filter, hidden)
			}
		}
	}
}

// TestPaletteSearchCursorBlinks verifies the search line's block cursor blinks
// while the palette is open: the blink chain toggles its visibility and re-arms
// itself on every message, and stops once the palette closes.
func TestPaletteSearchCursorBlinks(t *testing.T) {
	prev := paletteCursorBlinkInterval
	paletteCursorBlinkInterval = time.Millisecond
	t.Cleanup(func() { paletteCursorBlinkInterval = prev })

	m := newTestModel()
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.searchCursorVisible {
		t.Fatal("search cursor starts hidden")
	}

	// Drive the blink chain: each message flips the cursor's visibility and
	// re-arms the next one.
	seen := map[bool]bool{m.palette.searchCursorVisible: true}
	for range 4 {
		if cmd == nil {
			t.Fatal("blink chain died while the palette is open")
		}
		m, cmd = upd(m, cmd())
		seen[m.palette.searchCursorVisible] = true
	}
	if !seen[true] || !seen[false] {
		t.Error("search cursor never blinked")
	}

	// Closing the palette stops the chain: a late blink message is ignored and
	// no further command is armed.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.palette.open {
		t.Fatal("esc did not close the palette")
	}
	if _, next := upd(m, cmd()); next != nil {
		t.Error("blink chain kept running after the palette closed")
	}
}
