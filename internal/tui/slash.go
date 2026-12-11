package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// slashMenuVisibleRows caps how many commands the composer menu shows at
// once; longer filtered lists scroll around the selection.
const slashMenuVisibleRows = 6

// slashCommand is one entry of the composer's slash-command menu.
type slashCommand struct {
	name        string
	aliases     []string
	description string
	run         func(m *Model) tea.Cmd
}

// matches reports whether the command name or one of its aliases starts with
// the lower-case prefix.
func (c slashCommand) matches(prefix string) bool {
	if strings.HasPrefix(strings.ToLower(c.name), prefix) {
		return true
	}
	for _, alias := range c.aliases {
		if strings.HasPrefix(strings.ToLower(alias), prefix) {
			return true
		}
	}
	return false
}

// named reports whether name is exactly the command's name or one of its
// aliases, case-insensitively.
func (c slashCommand) named(name string) bool {
	if strings.EqualFold(c.name, name) {
		return true
	}
	for _, alias := range c.aliases {
		if strings.EqualFold(alias, name) {
			return true
		}
	}
	return false
}

// slashMenuState tracks the composer menu's selection and whether esc has
// dismissed it for the current filter.
type slashMenuState struct {
	cursor    int
	dismissed bool
}

// slashCommands returns the commands offered by the composer menu. Tab-aware
// entries are derived from the current session list, so the list is rebuilt on
// demand rather than cached.
func (m Model) slashCommands() []slashCommand {
	cmds := []slashCommand{
		{
			name:        "/clear",
			aliases:     []string{"/reset"},
			description: "clear the conversation history",
			run: func(m *Model) tea.Cmd {
				m.activeSession().convo.Clear()
				m.refreshTranscript()
				return nil
			},
		},
		{
			name:        "/new",
			description: "open a new chat tab",
			run:         func(m *Model) tea.Cmd { return m.addTab() },
		},
	}
	// /close is offered with a single tab too: closing the last tab resets it
	// to the landing screen (see Model.closeTab).
	cmds = append(cmds, slashCommand{
		name:        "/close",
		description: "close the current chat tab",
		run:         func(m *Model) tea.Cmd { return m.closeTab(m.active) },
	})
	cmds = append(cmds, slashCommand{
		name:        "/quit",
		aliases:     []string{"/exit", "/q"},
		description: "exit the application",
		run: func(m *Model) tea.Cmd {
			m.cancel()
			return tea.Quit
		},
	})
	return cmds
}

// slashFilter returns the command token being typed and whether the menu
// should consider it. The menu is hidden once the composer holds whitespace or
// a newline, so it only tracks the command name itself.
func (m Model) slashFilter() (string, bool) {
	value := m.input.Value()
	if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, " \n\t") {
		return "", false
	}
	return value, true
}

// filteredSlashCommands returns the commands matching the token being typed.
func (m Model) filteredSlashCommands() []slashCommand {
	filter, ok := m.slashFilter()
	if !ok {
		return nil
	}
	filter = strings.ToLower(filter)
	var out []slashCommand
	for _, cmd := range m.slashCommands() {
		if cmd.matches(filter) {
			out = append(out, cmd)
		}
	}
	return out
}

// slashMenuOpen reports whether the menu is currently shown: the composer has
// focus, the menu has not been dismissed with esc, and the filter matches at
// least one command. It is view-agnostic: the menu works on the landing view
// too, where it opens over the banner (see landingTitleBlock).
func (m Model) slashMenuOpen() bool {
	if !m.focusInput || m.slash.dismissed {
		return false
	}
	return len(m.filteredSlashCommands()) > 0
}

// slashMenuHeight is the number of rows the menu occupies, or 0 when hidden.
// The layout reserves this many rows above the composer.
func (m Model) slashMenuHeight() int {
	if !m.slashMenuOpen() {
		return 0
	}
	return min(len(m.filteredSlashCommands()), slashMenuVisibleRows)
}

// resetSlashMenu clears the menu selection and dismissal state.
func (m *Model) resetSlashMenu() {
	m.slash = slashMenuState{}
}

// moveSlashCursor moves the menu selection by delta, clamping at the ends.
func (m *Model) moveSlashCursor(delta int) {
	n := len(m.filteredSlashCommands())
	if n == 0 {
		return
	}
	m.slash.cursor += delta
	if m.slash.cursor < 0 {
		m.slash.cursor = 0
	}
	if m.slash.cursor >= n {
		m.slash.cursor = n - 1
	}
}

// selectedSlashCommand returns the highlighted command, clamping a stale
// cursor if the filter shrank the list.
func (m Model) selectedSlashCommand() (slashCommand, bool) {
	matches := m.filteredSlashCommands()
	if len(matches) == 0 {
		return slashCommand{}, false
	}
	idx := m.slash.cursor
	if idx < 0 {
		idx = 0
	}
	if idx >= len(matches) {
		idx = len(matches) - 1
	}
	return matches[idx], true
}

// runSelectedSlashCommand runs the highlighted command, closing the menu and
// clearing the composer.
func (m Model) runSelectedSlashCommand() (tea.Model, tea.Cmd) {
	cmd, ok := m.selectedSlashCommand()
	if !ok {
		return m.submit()
	}
	m.input.Reset()
	m.resetSlashMenu()
	m.resize()
	return m, cmd.run(&m)
}
