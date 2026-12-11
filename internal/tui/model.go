// Package tui implements the Bubble Tea chat interface.
package tui

import (
	"context"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"go-promptly/internal/chat"
	"go-promptly/internal/llm"
)

// eventMsg wraps a streamed event so it can travel through the update loop.
// id identifies the session that owns the stream, so closing or reordering
// tabs cannot misroute tokens into the wrong conversation. gen is the stream
// generation the event was produced under; events from a superseded generation
// (an esc-interrupted stream, or one replaced by a newer stream) are discarded
// so a cancelled stream can never touch the model.
type eventMsg struct {
	id  int
	gen int
	ev  llm.Event
}

// streamClosedMsg signals the client closed the event channel for a session.
// gen carries the stream generation the channel belonged to, for the same
// reason as eventMsg.
type streamClosedMsg struct{ id, gen int }

// session is one chat tab. Each tab has its own conversation, transcript
// scroll position, composer draft, stream state and landing screen: a fresh
// tab shows the landing view until its own first prompt is submitted.
type session struct {
	id        int
	convo     *chat.Conversation
	viewport  viewport.Model
	draft     string
	streaming bool
	events    <-chan llm.Event
	errText   string
	// streamGen counts the streams started for this session. Each stream's
	// events carry the generation they were produced under; events from older
	// generations are discarded (see handleEvent), so an interrupted stream's
	// trailing events cannot leak into the model or the conversation.
	streamGen int
	// landing is true until this tab's first prompt is submitted. While it is
	// set, View renders the landing view (banner + composer + key hints,
	// centred on screen) for this tab instead of the chat layout.
	landing bool
	ctx     context.Context
	cancel  context.CancelFunc
}

// Model is the root Bubble Tea model for the chat.
type Model struct {
	client     llm.Client
	sessions   []*session
	active     int
	nextID     int
	hover      int
	system     string
	seedSystem bool

	// agent indexes into agents: the assistant configuration shift+tab cycles
	// through. Its accent colour paints the composer's accent and the other
	// accent surfaces (see agents.go).
	agent int

	input   textarea.Model
	spinner spinner.Model

	focusInput bool

	// palette is the command palette dialog state (opened with ctrl+p).
	palette paletteState

	// slash is the composer's slash-command menu state (opened by typing "/").
	slash slashMenuState

	// focusCmd is the command returned by textarea.Focus during construction.
	// It arms the composer cursor's blink chain; the tag it carries must match
	// the cursor state on the model returned by New, so it has to be stored
	// here and handed to the runtime from Init rather than re-derived there
	// (Init receives a copy of the model, so any state it mutates is lost).
	focusCmd tea.Cmd

	ctx    context.Context
	cancel context.CancelFunc

	width, height int
	ready         bool
}

// New returns the initial chat model.
func New(client llm.Client, convo *chat.Conversation) Model {
	ta := textarea.New()
	// Strip the default styles that paint stray stripes (black cursor-line
	// band, black end-of-buffer foreground); see composerStyles.
	ta.FocusedStyle, ta.BlurredStyle = composerStyles()
	ta.Prompt = "" // no prompt glyphs; the composer is styled via its background
	ta.ShowLineNumbers = false
	ta.SetWidth(80)
	ta.SetHeight(composerTextHeight)
	// Enter sends; alt+enter (and shift+enter where the terminal reports
	// it) inserts a newline.
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "shift+enter")

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = styleAssistantLabel

	// Mirror the initial conversation's system-message setup in new tabs: the
	// caller may have seeded it (main does) or left it to NewConversation.
	seedSystem := false
	for _, msg := range convo.Messages() {
		if msg.Role == chat.RoleSystem {
			seedSystem = true
			break
		}
	}

	m := Model{
		client:     client,
		sessions:   []*session{{id: 0, convo: convo, viewport: viewport.New(80, 20), landing: true}},
		active:     0,
		nextID:     1,
		hover:      -1,
		system:     convo.SystemPrompt(),
		seedSystem: seedSystem,
		input:      ta,
		spinner:    sp,
		focusInput: true,
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.sessions[0].ctx, m.sessions[0].cancel = context.WithCancel(m.ctx)
	// Focus the composer and keep the returned command: it arms the cursor's
	// blink chain, and the tag it carries must match the cursor state on this
	// model. Init receives a copy of the model, so calling Focus there would
	// desynchronise the tag and kill the chain; instead Init hands this one to
	// the runtime.
	m.focusCmd = m.input.Focus() // composer starts focused
	m.refreshTranscript()
	return m
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	// m.focusCmd was produced by the Focus call in New, against the very
	// model state the runtime holds; re-calling Focus here would operate on a
	// copy and desynchronise the cursor's blink-tag bookkeeping.
	return tea.Batch(m.focusCmd, m.spinner.Tick)
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ready = true
		m.resize()
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case eventMsg:
		return m.handleEvent(msg.id, msg.gen, msg.ev)

	case streamClosedMsg:
		if idx := m.sessionIndex(msg.id); idx >= 0 && m.sessions[idx].streamGen == msg.gen {
			m.sessions[idx].streaming = false
			m.sessions[idx].events = nil
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		// Stop the tick chain once no chat is streaming; startStream starts it
		// again for the next request.
		if !m.anyStreaming() {
			return m, nil
		}
		// The transcript indicator is part of the scrolled content, so redraw
		// it on each frame to keep it moving even while tokens pause.
		if m.activeSession().streaming {
			m.refreshTranscript()
		}
		return m, cmd

	case cursor.BlinkMsg:
		// Keep the composer cursor's blink cycle alive: the textarea forwards
		// this to its cursor model, which toggles visibility and re-arms the
		// next blink command.
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd

	case paletteBlinkMsg:
		// Toggle the palette's search cursor while the dialog is open; the
		// chain stops once the palette closes because this case no longer
		// re-arms it.
		if !m.palette.open {
			return m, nil
		}
		m.palette.searchCursorVisible = !m.palette.searchCursorVisible
		return m, blinkPaletteCursor()
	}
	return m, nil
}

// resize adjusts child components to the current window size.
func (m *Model) resize() {
	if !m.ready {
		return
	}
	chrome := 1 /* tabs */ + styleBody.GetVerticalFrameSize() +
		1 /* footer */ + 2 /* footer vertical padding */ + composerBandHeight +
		m.slashMenuHeight()
	vpH := m.height - chrome
	if vpH < 1 {
		vpH = 1
	}
	w := m.bodyInnerWidth()
	for _, s := range m.sessions {
		s.viewport.Width = w
		s.viewport.Height = vpH
	}
	// The textarea fills the composer band to the right of the accent, which
	// renderInput draws separately. SetWidth counts the textarea's own
	// horizontal padding, so only the accent column is subtracted here. The
	// landing view is the exception: it draws the composer centred under the
	// logo at the landing width, capped to the terminal so it never overflows.
	if m.activeSession().landing {
		m.input.SetWidth(max(1, m.landingComposerBandWidth()-composerAccentWidth))
	} else {
		m.input.SetWidth(max(1, w-composerAccentWidth))
	}
	// SetHeight sets the editable viewport height; the base style's vertical
	// padding adds the surrounding blank rows, so the band is taller than this.
	m.input.SetHeight(composerTextHeight)
	m.refreshTranscript()
}

// activeSession returns the currently selected tab. There is always at least
// one session.
func (m Model) activeSession() *session {
	return m.sessions[m.active]
}

// sessionIndex maps a stable session id to its current tab position, or -1 if
// the tab has been closed.
func (m Model) sessionIndex(id int) int {
	for i, s := range m.sessions {
		if s.id == id {
			return i
		}
	}
	return -1
}

// newViewport returns a transcript viewport sized to the current layout.
func (m *Model) newViewport() viewport.Model {
	w, h := 80, 20
	if len(m.sessions) > 0 {
		w = m.activeSession().viewport.Width
		h = m.activeSession().viewport.Height
	}
	return viewport.New(w, h)
}

// newConversation returns a fresh conversation carrying the same system
// prompt setup as the initial session.
func (m Model) newConversation() *chat.Conversation {
	convo := chat.NewConversation(m.system)
	if m.seedSystem && m.system != "" {
		convo.Add(chat.Message{Role: chat.RoleSystem, Blocks: []chat.Block{
			chat.TextBlock{Text: m.system},
		}})
	}
	return convo
}

// addTab appends a new chat session and selects it. The new tab opens on its
// landing screen: the landing view stays up until that tab's own first prompt
// is submitted.
func (m *Model) addTab() tea.Cmd {
	m.sessions[m.active].draft = m.input.Value()
	ctx, cancel := context.WithCancel(m.ctx)
	m.sessions = append(m.sessions, &session{
		id:       m.nextID,
		convo:    m.newConversation(),
		viewport: m.newViewport(),
		landing:  true,
		ctx:      ctx,
		cancel:   cancel,
	})
	m.nextID++
	m.active = len(m.sessions) - 1
	m.hover = -1
	m.input.Reset()
	m.resetSlashMenu()
	if !m.focusInput {
		m.focusInput = true
		m.resize()
		return m.input.Focus()
	}
	m.resize()
	return nil
}

// closeTab removes a session and selects a neighbour. Closing the final tab
// instead resets it to its landing screen (see resetToLanding), so the app
// always has a chat to return to. Closing cancels the session's in-flight
// stream, if any.
func (m *Model) closeTab(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.sessions) {
		return nil
	}
	if len(m.sessions) == 1 {
		return m.resetToLanding()
	}
	closing := m.sessions[idx]
	closing.cancel()

	active := m.active
	if idx != active {
		m.sessions[active].draft = m.input.Value()
	}
	m.sessions = append(m.sessions[:idx], m.sessions[idx+1:]...)

	inputChanged := false
	switch {
	case idx < active:
		m.active = active - 1
	case idx == active:
		if idx >= len(m.sessions) {
			idx = len(m.sessions) - 1
		}
		m.active = idx
		m.input.SetValue(m.sessions[m.active].draft)
		inputChanged = true
	}

	m.hover = -1
	if inputChanged {
		m.resetSlashMenu()
	}
	if !m.focusInput {
		m.focusInput = true
		m.resize()
		return m.input.Focus()
	}
	m.resize()
	return nil
}

// resetToLanding resets the sole session to its landing state: the
// conversation is cleared, any in-flight stream is cancelled (its trailing
// events discarded by the generation bump, the orphaned channel drained so
// the cancelled client's sends never block — the same dance interruptStream
// performs), the composer and draft are emptied, and the landing view is shown
// again. Closing the final tab does this instead of removing the last session,
// so the app always has a chat to return to.
func (m *Model) resetToLanding() tea.Cmd {
	s := m.activeSession()
	if orphan := s.events; orphan != nil {
		go func() {
			for range orphan {
			}
		}()
	}
	s.cancel()
	s.ctx, s.cancel = context.WithCancel(m.ctx)
	s.streamGen++
	s.streaming = false
	s.events = nil
	s.errText = ""
	s.convo.Clear()
	s.draft = ""
	s.landing = true

	m.hover = -1
	m.input.Reset()
	m.resetSlashMenu()
	if !m.focusInput {
		m.focusInput = true
		m.resize()
		return m.input.Focus()
	}
	m.resize()
	return nil
}

// switchTab selects a session, wrapping around at either end. The composer
// draft belongs to the session it was typed in and is swapped on the way.
func (m *Model) switchTab(idx int) {
	if len(m.sessions) == 0 {
		return
	}
	idx %= len(m.sessions)
	if idx < 0 {
		idx += len(m.sessions)
	}
	if idx == m.active {
		return
	}
	m.sessions[m.active].draft = m.input.Value()
	m.active = idx
	m.input.SetValue(m.sessions[idx].draft)
	m.resetSlashMenu()
	m.resize()
}

// refreshTranscript re-renders the active conversation into its viewport,
// keeping the scroll position pinned to the bottom when the user was already
// there.
func (m *Model) refreshTranscript() {
	s := m.activeSession()
	atBottom := s.viewport.AtBottom() || !m.ready
	s.viewport.SetContent(renderTranscript(s.convo, s.streaming, m.spinner.View(), m.bodyInnerWidth(), m.currentAgent().Accent))
	if atBottom {
		s.viewport.GotoBottom()
	}
}

// startStream begins a streaming request for the active session's history.
// Each stream bumps the session's generation counter; the events it produces
// carry that generation so esc-interrupted or superseded streams are ignored.
func (m *Model) startStream() tea.Cmd {
	s := m.activeSession()
	s.convo.Add(chat.Message{Role: chat.RoleAssistant})
	s.streaming = true
	s.errText = ""
	s.streamGen++
	gen := s.streamGen
	s.events = m.client.Stream(s.ctx, s.convo.Messages())
	return tea.Batch(m.readEvents(s.id, gen, s.events), m.spinner.Tick)
}

// interruptStream aborts the active session's in-flight stream, keeping
// whatever was streamed so far. The session's context is replaced so the next
// prompt can stream again, and the generation counter is bumped so the
// cancelled stream's trailing events are discarded instead of touching the
// model. The orphaned channel is drained in the background so the cancelled
// client's sends can never block on a full buffer. Sessions are shared by
// pointer, so the value receiver still mutates the live session state.
func (m Model) interruptStream() (tea.Model, tea.Cmd) {
	s := m.activeSession()
	if !s.streaming {
		return m, nil
	}
	orphan := s.events
	s.cancel()
	s.ctx, s.cancel = context.WithCancel(m.ctx)
	s.streamGen++
	s.streaming = false
	s.events = nil
	s.convo.TrimTrailingEmptyAssistant()
	m.refreshTranscript()
	if orphan != nil {
		go func() {
			for range orphan {
			}
		}()
	}
	return m, nil
}

// readEvents pulls the next event from a session's stream channel.
func (m *Model) readEvents(id, gen int, events <-chan llm.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return streamClosedMsg{id: id, gen: gen}
		}
		return eventMsg{id: id, gen: gen, ev: ev}
	}
}

// anyStreaming reports whether any chat session is currently streaming.
func (m Model) anyStreaming() bool {
	for _, s := range m.sessions {
		if s.streaming {
			return true
		}
	}
	return false
}
