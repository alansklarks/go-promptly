package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"go-promptly/internal/chat"
)

// TestSlashMenuOpensAboveComposer verifies typing "/" opens the command menu
// above the composer, styled with the composer band, and that it reserves
// transcript rows instead of pushing the layout past the window.
func TestSlashMenuOpensAboveComposer(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModelInChat()
		viewportHeight := m.activeSession().viewport.Height

		m = typeRunes(m, "/")
		if !m.slashMenuOpen() {
			t.Fatal("typing / did not open the slash menu")
		}
		if got, want := m.slashMenuHeight(), len(m.slashCommands()); got != want {
			t.Fatalf("menu height = %d, want %d", got, want)
		}
		if got, want := m.activeSession().viewport.Height, viewportHeight-m.slashMenuHeight(); got != want {
			t.Errorf("transcript height = %d, want %d after reserving the menu", got, want)
		}

		out := m.View()
		if bg := backgroundSeq(colorInputBg); !strings.Contains(out, bg) {
			t.Error("slash menu does not paint the composer band background")
		}

		plain := ansiEscape.ReplaceAllString(out, "")
		lines := strings.Split(plain, "\n")
		if len(lines) != m.height {
			t.Fatalf("view has %d rows, want the window height %d", len(lines), m.height)
		}

		menuRow, composerRow := -1, -1
		for i, line := range lines {
			switch {
			case strings.Contains(line, "/clear"):
				menuRow = i
			case strings.Contains(line, "▌ /") && !strings.Contains(line, "/clear"):
				composerRow = i
			}
		}
		if menuRow < 0 || composerRow < 0 {
			t.Fatalf("missing menu or composer row:\n%s", plain)
		}
		if menuRow >= composerRow {
			t.Errorf("menu row %d is not above the composer row %d", menuRow, composerRow)
		}

		for _, cmd := range m.filteredSlashCommands() {
			if !strings.HasPrefix(cmd.name, "/") {
				t.Errorf("menu command %q does not start with /", cmd.name)
			}
		}
	})
}

// TestSlashMenuFiltersAndNavigates verifies the menu narrows as the command
// name is typed, up/down move the selection, and esc dismisses it until the
// text changes again.
func TestSlashMenuFiltersAndNavigates(t *testing.T) {
	m := newTestModelInChat()
	m = typeRunes(m, "/")
	if got := len(m.filteredSlashCommands()); got != 4 {
		t.Fatalf("unfiltered command count = %d, want 4", got)
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyDown})
	if cmd, _ := m.selectedSlashCommand(); cmd.name != "/new" {
		t.Errorf("down selected %q, want /new", cmd.name)
	}
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyUp})
	if cmd, _ := m.selectedSlashCommand(); cmd.name != "/clear" {
		t.Errorf("up selected %q, want /clear", cmd.name)
	}

	m = typeRunes(m, "cl")
	filtered := m.filteredSlashCommands()
	if len(filtered) != 2 || filtered[0].name != "/clear" || filtered[1].name != "/close" {
		t.Fatalf("filter /cl matched %d commands, want /clear then /close", len(filtered))
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.slashMenuOpen() {
		t.Error("esc did not dismiss the menu")
	}
	if m.input.Value() != "/cl" {
		t.Errorf("esc changed the composer text to %q", m.input.Value())
	}

	m = typeRunes(m, "e")
	if !m.slashMenuOpen() {
		t.Error("typing after esc did not reopen the menu")
	}
}

// TestSlashMenuDismissalKeepsViewWithinWindow verifies that dismissing the menu
// also removes its rows from the rendered view: the layout gives the menu's rows
// back to the transcript, so the view must stay exactly the window height
// instead of overflowing it. The menu must likewise stop being drawn when tab
// moves focus to the transcript while it is open.
func TestSlashMenuDismissalKeepsViewWithinWindow(t *testing.T) {
	m := newTestModelInChat()
	m = typeRunes(m, "/")
	viewportWithMenu := m.activeSession().viewport.Height
	menuRows := m.slashMenuHeight()
	if menuRows == 0 {
		t.Fatal("typing / did not open the menu")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.slashMenuOpen() {
		t.Fatal("esc did not dismiss the menu")
	}
	// The dismissed menu's rows go back to the transcript.
	if got, want := m.activeSession().viewport.Height, viewportWithMenu+menuRows; got != want {
		t.Errorf("transcript height after esc = %d, want %d", got, want)
	}

	// The view must stay exactly the window height: a dismissed menu must not
	// still be drawn above the composer, or the screen overflows.
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	if lines := strings.Split(plain, "\n"); len(lines) != m.height {
		t.Errorf("view has %d rows after esc, want the window height %d", len(lines), m.height)
	}
	if strings.Contains(plain, "/clear") {
		t.Error("dismissed menu is still rendered above the composer")
	}

	// Tab moves focus to the transcript, hiding the menu; the view must still
	// fit the window.
	m = typeRunes(m, "c") // reopens the menu filtered to /clear
	if !m.slashMenuOpen() {
		t.Fatal("typing after esc did not reopen the menu")
	}
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyTab})
	if lines := strings.Split(ansiEscape.ReplaceAllString(m.View(), ""), "\n"); len(lines) != m.height {
		t.Errorf("view has %d rows after tab, want the window height %d", len(lines), m.height)
	}
}

// TestSlashMenuRunsCommands verifies enter runs the highlighted command, not
// the raw text: /new opens a tab, /clear wipes the history, and /quit quits.
func TestSlashMenuRunsCommands(t *testing.T) {
	m := newTestModel()

	m = typeRunes(m, "/new")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if len(m.sessions) != 2 {
		t.Fatalf("tabs after /new = %d, want 2", len(m.sessions))
	}
	if m.input.Value() != "" {
		t.Errorf("composer not cleared after running a command: %q", m.input.Value())
	}
	if m.slashMenuOpen() {
		t.Error("menu still open after running /new")
	}

	m = typeRunes(m, "/close")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if len(m.sessions) != 1 {
		t.Fatalf("tabs after /close = %d, want 1", len(m.sessions))
	}

	m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
		chat.TextBlock{Text: "hello"},
	}})
	m = typeRunes(m, "/cle")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Errorf("history after /clear = %d, want 0", got)
	}

	m = typeRunes(m, "/quit")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("/quit did not return a command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("/quit did not quit")
	}
}

// TestSlashMenuCloseCommandAlwaysOffered verifies /close joins the menu with a
// single tab too: closing the last tab resets it to the landing screen.
func TestSlashMenuCloseCommandAlwaysOffered(t *testing.T) {
	m := newTestModel()
	found := false
	for _, cmd := range m.slashCommands() {
		if cmd.name == "/close" {
			found = true
		}
	}
	if !found {
		t.Fatal("/close is missing with a single tab")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	found = false
	for _, cmd := range m.slashCommands() {
		if cmd.name == "/close" {
			found = true
		}
	}
	if !found {
		t.Fatal("/close is missing with multiple tabs")
	}
}
