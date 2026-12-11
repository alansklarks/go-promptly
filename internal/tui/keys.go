package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"go-promptly/internal/chat"
	"go-promptly/internal/llm"
)

// handleKey routes keyboard input depending on focus and streaming state.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		m.cancel() // abort any in-flight stream
		return m, tea.Quit

	case tea.KeyCtrlP:
		return m, m.togglePalette()
	}

	// The command palette is modal: while it is open, every other key belongs
	// to it, so the composer and transcript see nothing.
	if m.palette.open {
		return m.handlePaletteKey(msg)
	}

	// While a prompt is streaming, esc interrupts it — the footer status shows
	// the "esc interrupt" legend next to the spinner to advertise this. The
	// slash menu keeps its own esc-to-dismiss handling, so it takes priority
	// while open (handleInputKey).
	if msg.Type == tea.KeyEsc && m.activeSession().streaming && !m.slashMenuOpen() {
		return m.interruptStream()
	}

	switch msg.Type {
	case tea.KeyCtrlT:
		return m, m.addTab()

	case tea.KeyCtrlRight, tea.KeyCtrlPgDown:
		m.switchTab(m.active + 1)
		return m, nil

	case tea.KeyCtrlLeft, tea.KeyCtrlPgUp:
		m.switchTab(m.active - 1)
		return m, nil

	case tea.KeyTab:
		// Toggle focus between the composer and the scrollable transcript.
		// Focus controls whether the slash menu is shown, so the layout has to
		// reflow when it changes height.
		before := m.slashMenuHeight()
		m.focusInput = !m.focusInput
		var cmd tea.Cmd
		if m.focusInput {
			cmd = m.input.Focus()
		}
		if m.slashMenuHeight() != before {
			m.resize()
		}
		return m, cmd

	case tea.KeyShiftTab:
		// Cycle the assistant agent (see agents.go). Handled here, before the
		// focus routing, so it works wherever a textarea is focused — the
		// landing composer and the chat composer — and from the transcript
		// too. The active agent's accent colour repaints the accent surfaces.
		m.cycleAgent()
		return m, nil
	}

	if m.focusInput {
		return m.handleInputKey(msg)
	}
	return m.handleScrollKey(msg)
}

// handleMouse manages the tab strip: motion tracks which tab shows its close
// affordance, clicking a tab selects it, clicking the "+" adds a session, and
// clicking the hovered tab's "x" closes it. While the command palette is open
// the dialog covers the tab strip, so the only mouse target is the esc hint on
// the search line: clicking it closes the dialog, the same as pressing esc.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.palette.open {
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft &&
			m.paletteEscHintHit(msg.X, msg.Y) {
			m.closePalette()
		}
		return m, nil
	}
	if msg.Action == tea.MouseActionMotion {
		m.hover = -1
		if msg.Y == 0 {
			if idx, add := m.tabAt(msg.X); !add {
				m.hover = idx
			}
		}
		return m, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft || msg.Y != 0 {
		return m, nil
	}
	if idx, ok := m.closeAt(msg.X); ok {
		return m, m.closeTab(idx)
	}
	idx, add := m.tabAt(msg.X)
	if add {
		return m, m.addTab()
	}
	if idx >= 0 {
		m.switchTab(idx)
	}
	return m, nil
}

// handleInputKey processes keys while the composer has focus.
func (m Model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// While the slash-command menu is open it consumes up/down to move the
	// selection, enter to run it, and esc to dismiss it.
	if m.slashMenuOpen() {
		switch msg.Type {
		case tea.KeyUp:
			m.moveSlashCursor(-1)
			return m, nil
		case tea.KeyDown:
			m.moveSlashCursor(1)
			return m, nil
		case tea.KeyEsc:
			m.slash.dismissed = true
			m.resize()
			return m, nil
		case tea.KeyEnter:
			if !msg.Alt && !m.activeSession().streaming {
				return m.runSelectedSlashCommand()
			}
		}
	}

	// Only a plain enter submits. alt+enter must reach the textarea, whose
	// InsertNewline binding inserts a newline instead.
	if msg.Type == tea.KeyEnter && !msg.Alt && !m.activeSession().streaming {
		return m.submit()
	}

	beforeHeight := m.slashMenuHeight()
	beforeValue := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != beforeValue {
		// The filter changed: restart the selection at the first match and
		// let a dismissed menu reopen as the user keeps typing.
		m.slash.cursor = 0
		m.slash.dismissed = false
	}
	if m.slashMenuHeight() != beforeHeight {
		// Opening, closing, or resizing the menu changes how many rows the
		// transcript can occupy.
		m.resize()
	}
	return m, cmd
}

// handleScrollKey processes keys while the transcript has focus.
func (m Model) handleScrollKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		before := m.slashMenuHeight()
		m.focusInput = true
		cmd := m.input.Focus()
		if m.slashMenuHeight() != before {
			m.resize()
		}
		return m, cmd
	}
	var cmd tea.Cmd
	s := m.activeSession()
	s.viewport, cmd = s.viewport.Update(msg)
	return m, cmd
}

// submit sends the composed text, or runs a local slash command.
func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		return m, nil
	}
	// The tab's first submit ends its landing view: the chat layout takes over.
	m.activeSession().landing = false
	m.input.Reset()
	m.resetSlashMenu()
	m.resize()

	if strings.HasPrefix(text, "/") {
		return m.runCommand(text)
	}

	s := m.activeSession()
	s.convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
		chat.TextBlock{Text: text},
	}})
	return m, m.startStream()
}

// runCommand runs a local slash command by name or alias.
func (m Model) runCommand(text string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(text)
	name := strings.ToLower(fields[0])
	for _, cmd := range m.slashCommands() {
		if cmd.named(name) {
			return m, cmd.run(&m)
		}
	}
	m.activeSession().errText = "unknown command: " + fields[0] + " (try /clear, /new or /quit)"
	return m, nil
}

// handleEvent applies one streamed event to the session that owns it. Events
// from a superseded stream generation (an esc-interrupted stream, or one
// replaced by a newer stream) are discarded: the session has moved on, and the
// stale events must not touch its conversation or state.
func (m Model) handleEvent(id, gen int, ev llm.Event) (tea.Model, tea.Cmd) {
	idx := m.sessionIndex(id)
	if idx < 0 {
		// The tab was closed after the event was dispatched; ignore it.
		return m, nil
	}
	if m.sessions[idx].streamGen != gen {
		// The event belongs to a stream this session has moved past; ignore it.
		return m, nil
	}
	s := m.sessions[idx]
	switch ev.Type {
	case llm.EventToken:
		s.convo.AppendAssistantText(ev.Token)
		if idx == m.active {
			m.refreshTranscript()
		}
		return m, m.readEvents(id, gen, s.events)

	case llm.EventToolCall:
		s.convo.AppendAssistantBlock(ev.Call)
		if idx == m.active {
			m.refreshTranscript()
		}
		return m, m.readEvents(id, gen, s.events)

	case llm.EventDone:
		s.streaming = false
		s.events = nil
		if idx == m.active {
			m.refreshTranscript()
		}
		return m, nil

	case llm.EventError:
		s.streaming = false
		s.events = nil
		s.errText = ev.Err.Error()
		s.convo.TrimTrailingEmptyAssistant()
		if idx == m.active {
			m.refreshTranscript()
		}
		return m, nil
	}
	return m, nil
}
