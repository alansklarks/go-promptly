package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"go-promptly/internal/chat"
	"go-promptly/internal/llm"
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*m")

// upd delivers msg to the model, asserting the concrete type back.
func upd(m Model, msg tea.Msg) (Model, tea.Cmd) {
	out, cmd := m.Update(msg)
	return out.(Model), cmd
}

// typeRunes feeds individual rune key events into the model.
func typeRunes(m Model, s string) Model {
	for _, r := range s {
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

// pump executes commands (stream events, spinner ticks) until the model
// goes idle. It mirrors what the Bubble Tea runtime does: batch messages
// are flattened and every resulting command is executed. It fails the test
// if the update loop never settles.
func pump(t *testing.T, m Model, start tea.Cmd) Model {
	t.Helper()
	queue := []tea.Cmd{start}
	for iter := 0; len(queue) > 0; iter++ {
		if iter > 100000 {
			t.Fatal("update loop did not settle")
		}
		cmd := queue[0]
		queue = queue[1:]
		if cmd == nil {
			continue
		}
		msg := cmd()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		// Stop re-arming the spinner once streaming is over.
		if _, ok := msg.(spinner.TickMsg); ok && !m.anyStreaming() {
			continue
		}
		out, next := m.Update(msg)
		m = out.(Model)
		if next != nil {
			queue = append(queue, next)
		}
	}
	return m
}

func newTestModel() Model {
	return newTestModelSized(80)
}

// newTestModelSized returns a test model sized to the given terminal width.
func newTestModelSized(width int) Model {
	m := New(llm.NewMock(0), chat.NewConversation("be helpful"))
	m, _ = upd(m, tea.WindowSizeMsg{Width: width, Height: 24})
	return m
}

// newTestModelInChat returns a model that has left the landing view: the first
// prompt has been submitted, so the chat layout (tabs, transcript, composer,
// footer) is what View renders. Tests of chat-layout behaviour start here
// because the landing view is the app's initial screen.
func newTestModelInChat() Model {
	m := newTestModel()
	m.activeSession().landing = false
	m.resize()
	return m
}

func TestChatFlowHeadless(t *testing.T) {
	m := newTestModel()

	// Type a message and submit with enter.
	m = typeRunes(m, "hello world")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)

	if m.activeSession().streaming {
		t.Fatal("model still streaming after pump")
	}
	if got := m.activeSession().convo.Len(); got != 2 {
		t.Fatalf("history length = %d, want 2 (user + assistant)", got)
	}

	user := m.activeSession().convo.Messages()[0]
	if user.Role != chat.RoleUser || user.Text() != "hello world" {
		t.Errorf("user message = %+v", user)
	}

	assistant := m.activeSession().convo.Messages()[1]
	if assistant.Role != chat.RoleAssistant {
		t.Errorf("assistant role = %v", assistant.Role)
	}
	// Expected blocks: streamed text, mock tool call, continuation text.
	if len(assistant.Blocks) != 3 {
		t.Fatalf("assistant blocks = %d, want 3", len(assistant.Blocks))
	}
	if _, ok := assistant.Blocks[1].(chat.ToolCallBlock); !ok {
		t.Errorf("block 1 = %T, want ToolCallBlock", assistant.Blocks[1])
	}
	if !strings.Contains(assistant.Text(), "hello world") {
		t.Errorf("assistant text missing echo: %q", assistant.Text())
	}

	// The rendered view must show both sides and the tool call. User turns are
	// drawn as composer-style boxes, and assistant turns are unlabelled. The
	// footer's idle status is the workspace label (cwd:branch), not a message
	// count.
	view := m.View()
	for _, want := range []string{"get_weather", workspaceLabel(), "hello world"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q", want)
		}
	}
	if strings.Contains(view, "you ›") {
		t.Error("view still shows the redundant user label")
	}
	if strings.Contains(view, "ai  ›") {
		t.Error("view still shows the assistant label")
	}

	// Input was cleared after sending.
	if m.input.Value() != "" {
		t.Errorf("input not cleared: %q", m.input.Value())
	}
}

func TestSlashCommands(t *testing.T) {
	m := newTestModel()

	m = typeRunes(m, "/clear")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.activeSession().convo.Len() != 0 {
		t.Errorf("/clear left %d messages", m.activeSession().convo.Len())
	}

	m = typeRunes(m, "/bogus")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if !strings.Contains(m.activeSession().errText, "unknown command") {
		t.Errorf("errText = %q, want unknown-command notice", m.activeSession().errText)
	}

	m = typeRunes(m, "/quit")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Error("/quit did not return a command")
	}
}

func TestCtrlCQuits(t *testing.T) {
	m := newTestModel()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Error("ctrl+c did not return a command")
	}
}

func TestFocusToggleAndScrollMode(t *testing.T) {
	m := newTestModel()
	if !m.focusInput {
		t.Fatal("input should start focused")
	}

	// Seed enough content that the viewport can scroll.
	for i := range 40 {
		m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
			chat.TextBlock{Text: "filler line " + string(rune('a'+i%26))},
		}})
	}
	m.refreshTranscript()

	// Tab moves focus to the transcript.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.focusInput {
		t.Error("tab did not move focus to transcript")
	}

	// In scroll mode, pgdown scrolls the viewport.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyPgDown})
	if m.activeSession().viewport.YOffset == 0 {
		t.Error("pgdown did not scroll viewport in scroll mode")
	}

	// Esc returns focus to the input.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.focusInput {
		t.Error("esc did not return focus to input")
	}
}

func TestEnterBlockedWhileStreaming(t *testing.T) {
	m := newTestModel()
	m.activeSession().streaming = true
	before := m.activeSession().convo.Len()
	m = typeRunes(m, "queued message")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeSession().convo.Len() != before {
		t.Error("enter submitted while streaming")
	}
}

// TestEscInterruptsStream verifies esc aborts an in-flight stream: the session
// stops streaming, no error is recorded, and the empty assistant turn opened
// for the aborted stream is trimmed while the user turn stays.
func TestEscInterruptsStream(t *testing.T) {
	m := newTestModel()
	m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
		chat.TextBlock{Text: "hello"},
	}})
	m.activeSession().convo.Add(chat.Message{Role: chat.RoleAssistant})
	m.activeSession().streaming = true

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.activeSession().streaming {
		t.Error("esc did not stop the stream")
	}
	if m.activeSession().errText != "" {
		t.Errorf("interrupt recorded an error: %q", m.activeSession().errText)
	}
	if got := m.activeSession().convo.Len(); got != 1 {
		t.Errorf("history after interrupt = %d messages, want 1 (user turn kept, empty assistant trimmed)", got)
	}
	// The footer no longer carries the streaming status or its legend.
	plain := ansiEscape.ReplaceAllString(m.renderFooter(m.bodyInnerWidth()), "")
	if strings.Contains(plain, "esc interrupt") {
		t.Errorf("interrupt legend still shown after the stream ended: %q", plain)
	}
}

// TestEscInterruptsLiveStream drives a real (mock) stream and interrupts it
// with esc mid-flight: the model settles idle with no error, and events from
// the aborted stream's generation are discarded instead of leaking into the
// conversation.
func TestEscInterruptsLiveStream(t *testing.T) {
	m := New(llm.NewMock(5*time.Millisecond), chat.NewConversation("be helpful"))
	m, _ = upd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = typeRunes(m, "hello")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.activeSession().streaming {
		t.Fatal("stream not in flight after submit")
	}
	abortedGen := m.activeSession().streamGen

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.activeSession().streaming {
		t.Fatal("esc did not stop the stream")
	}
	if m.activeSession().errText != "" {
		t.Errorf("interrupt surfaced an error: %q", m.activeSession().errText)
	}

	// An event from the aborted stream's generation must not reach the
	// conversation, even though the cancelled client may still deliver it.
	before := m.activeSession().convo.Len()
	m, _ = upd(m, eventMsg{id: m.sessions[0].id, gen: abortedGen, ev: llm.Event{
		Type: llm.EventToken, Token: "stale",
	}})
	if got := m.activeSession().convo.Len(); got != before {
		t.Errorf("stale event changed history: %d -> %d", before, got)
	}

	// A fresh prompt after the interrupt streams normally again: the session's
	// context was replaced, so the cancelled stream does not poison it.
	m = typeRunes(m, "again")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.activeSession().streaming {
		t.Fatal("still streaming after the follow-up pump")
	}
	if m.activeSession().errText != "" {
		t.Errorf("follow-up stream surfaced an error: %q", m.activeSession().errText)
	}
	// History: user "hello", user "again", plus the streamed reply.
	if got := m.activeSession().convo.Len(); got != 3 {
		t.Errorf("history after follow-up stream = %d messages, want 3", got)
	}
}

// TestEscDismissesSlashMenuWhileStreaming verifies the slash menu keeps its
// esc-to-dismiss behaviour while a stream is in flight: esc closes the menu
// instead of interrupting the stream.
func TestEscDismissesSlashMenuWhileStreaming(t *testing.T) {
	m := newTestModelInChat()
	m.activeSession().streaming = true
	m = typeRunes(m, "/")
	if !m.slashMenuOpen() {
		t.Fatal("slash menu did not open")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !m.activeSession().streaming {
		t.Error("esc interrupted the stream while the slash menu was open")
	}
	if m.slashMenuOpen() {
		t.Error("esc did not dismiss the slash menu")
	}
}

// TestAltEnterInsertsNewline verifies alt+enter reaches the textarea instead of
// submitting the message.
func TestAltEnterInsertsNewline(t *testing.T) {
	m := newTestModel()
	m = typeRunes(m, "hello")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	if got, want := m.input.Value(), "hello\n"; got != want {
		t.Fatalf("input = %q, want %q", got, want)
	}
	if m.activeSession().convo.Len() != 0 {
		t.Error("alt+enter submitted the message")
	}
	if m.activeSession().streaming {
		t.Error("alt+enter started a stream")
	}
}

// TestStreamingIndicatorsAnimate verifies the shared spinner advances while a
// chat is streaming, so the transcript, tab and footer indicators all move.
func TestStreamingIndicatorsAnimate(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT}) // second tab
	m.sessions[0].streaming = true
	m.sessions[1].streaming = true

	frames := map[string]bool{}
	for range 16 {
		msg := m.spinner.Tick()
		out, _ := upd(m, msg)
		m = out
		frames[ansiEscape.ReplaceAllString(m.spinner.View(), "")] = true
	}
	if len(frames) < 2 {
		t.Errorf("spinner did not animate: %d distinct frames", len(frames))
	}
}

// TestCursorBlinkChain verifies the composer cursor's blink cycle survives
// repeated updates: every cursor.BlinkMsg must be routed back into the
// textarea, which re-arms the next blink command. If the message is dropped
// the chain dies and the cursor freezes.
func TestCursorBlinkChain(t *testing.T) {
	m := newTestModel()
	m.input.Cursor.BlinkSpeed = time.Millisecond

	cmd := m.input.Focus() // starts the blink chain
	before := m.input.Cursor.Blink
	for range 3 {
		if cmd == nil {
			t.Fatal("cursor blink chain died")
		}
		m, cmd = upd(m, cmd()) // cmd() yields a cursor.BlinkMsg
	}
	if m.input.Cursor.Blink == before {
		t.Error("cursor blink state never toggled")
	}
}

// TestTabsStartNewChatSessions verifies that adding a tab creates an
// independent conversation and that switching preserves each history.
func TestTabsStartNewChatSessions(t *testing.T) {
	m := newTestModel()
	if len(m.sessions) != 1 {
		t.Fatalf("initial sessions = %d, want 1", len(m.sessions))
	}

	m = typeRunes(m, "first chat")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)

	// ctrl+t appends and selects a fresh session.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if len(m.sessions) != 2 {
		t.Fatalf("sessions after new tab = %d, want 2", len(m.sessions))
	}
	if m.active != 1 {
		t.Fatalf("active tab = %d, want 1", m.active)
	}
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Fatalf("new tab history = %d, want empty", got)
	}
	if first := m.activeSession().convo.Messages(); len(first) != 0 {
		t.Errorf("new tab messages = %d, want none", len(first))
	}

	m = typeRunes(m, "second chat")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)

	// ctrl+left returns to the first session without its history changing.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlLeft})
	if m.active != 0 {
		t.Fatalf("active tab after ctrl+left = %d, want 0", m.active)
	}
	if got := m.activeSession().convo.Messages()[0].Text(); got != "first chat" {
		t.Errorf("first tab user message = %q, want %q", got, "first chat")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlRight})
	if got := m.activeSession().convo.Messages()[0].Text(); got != "second chat" {
		t.Errorf("second tab user message = %q, want %q", got, "second chat")
	}
}

// TestNewTabOpensOnLandingScreen verifies that a freshly opened tab shows the
// landing screen for that tab: the banner returns and stays until the new tab's
// own first prompt is submitted, while tabs that have already been used keep
// showing the chat layout. With more than one tab open the tab strip stays
// visible on the landing page too.
func TestNewTabOpensOnLandingScreen(t *testing.T) {
	m := newTestModel()
	m = typeRunes(m, "first chat")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)

	// ctrl+t opens a new tab on its landing screen: the banner is drawn, the
	// chat transcript and footer are hidden, and the tab strip stays visible
	// at the top because more than one tab is open.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if !m.activeSession().landing {
		t.Fatal("new tab did not open on the landing screen")
	}
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	if !strings.Contains(plain, strings.TrimSpace(strings.Split(landingBanner, "\n")[0])) {
		t.Error("new tab does not show the landing banner")
	}
	if !strings.Contains(plain, "chat 1") {
		t.Error("new tab's landing page hides the tab strip")
	}
	// The landing page with the strip still fills exactly the window.
	if lines := strings.Split(plain, "\n"); len(lines) != m.height {
		t.Errorf("landing page with the tab strip has %d rows, want the window height %d", len(lines), m.height)
	}

	// The new tab's first prompt ends its landing view.
	m = typeRunes(m, "second chat")
	m, cmd = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.activeSession().landing {
		t.Fatal("new tab still on the landing screen after its first prompt")
	}

	// Switching to the used tab shows its chat layout: its landing view ended
	// with its own first prompt.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlLeft})
	if m.activeSession().landing {
		t.Error("switching to a used tab re-showed the landing screen")
	}
}

// TestSwitchTabsKeepsDrafts verifies the composer text belongs to the tab it
// was typed in.
func TestSwitchTabsKeepsDrafts(t *testing.T) {
	m := newTestModel()
	m = typeRunes(m, "draft one")

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if got := m.input.Value(); got != "" {
		t.Fatalf("new tab composer = %q, want empty", got)
	}

	m = typeRunes(m, "draft two")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlLeft})
	if got := m.input.Value(); got != "draft one" {
		t.Errorf("first tab draft = %q, want %q", got, "draft one")
	}

	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlRight})
	if got := m.input.Value(); got != "draft two" {
		t.Errorf("second tab draft = %q, want %q", got, "draft two")
	}
}

// TestMouseClicksTabsAndAddButton verifies the tab strip's click targets,
// including the "+" control to the right of the tabs.
func TestMouseClicksTabsAndAddButton(t *testing.T) {
	m := newTestModel()
	click := func(m Model, x int) Model {
		m, _ = upd(m, tea.MouseMsg{
			X:      x,
			Y:      0,
			Action: tea.MouseActionPress,
			Button: tea.MouseButtonLeft,
		})
		return m
	}

	firstWidth := m.tabWidth(0)
	m = click(m, firstWidth) // the "+" follows the first tab
	if len(m.sessions) != 2 || m.active != 1 {
		t.Fatalf("clicking + did not add a tab: sessions = %d, active = %d", len(m.sessions), m.active)
	}

	m = click(m, 0)
	if m.active != 0 {
		t.Errorf("clicking first tab selected %d, want 0", m.active)
	}

	m = click(m, firstWidth)
	if m.active != 1 {
		t.Errorf("clicking second tab selected %d, want 1", m.active)
	}
}

// hoverTab moves the pointer into the left padding of the i-th tab.
func hoverTab(m Model, i int) Model {
	x := 1
	for j := 0; j < i; j++ {
		x += m.tabWidth(j)
	}
	m, _ = upd(m, tea.MouseMsg{Action: tea.MouseActionMotion, X: x, Y: 0})
	return m
}

// tabCloseX returns the column of the close "x" on a hovered tab.
func tabCloseX(m Model, i int) int {
	x := 0
	for j := 0; j < i; j++ {
		x += m.tabWidth(j)
	}
	return x + m.tabWidth(i) - 2
}

// TestHoverShowsTabCloseButton verifies the trailing "x" appears only while
// the pointer is over a closable tab.
func TestHoverShowsTabCloseButton(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})

	m = hoverTab(m, 0)
	plain := ansiEscape.ReplaceAllString(m.renderTabs(), "")
	if !strings.Contains(plain, "chat 1 x") {
		t.Errorf("hovered tab does not show close control: %q", plain)
	}
	if strings.Contains(plain, "chat 2 x") {
		t.Errorf("non-hovered tab shows close control: %q", plain)
	}

	m, _ = upd(m, tea.MouseMsg{Action: tea.MouseActionMotion, X: 1, Y: 5})
	if m.hover != -1 {
		t.Errorf("hover = %d after leaving the tab strip, want -1", m.hover)
	}
	if plain := ansiEscape.ReplaceAllString(m.renderTabs(), ""); strings.Contains(plain, "x") {
		t.Errorf("close control still visible after leaving: %q", plain)
	}
}

// TestClickingCloseXClosesTab verifies clicking the hovered tab's "x" removes
// that session and selects a neighbour.
func TestClickingCloseXClosesTab(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT}) // two tabs, second active
	m = typeRunes(m, "second draft")

	m = hoverTab(m, 1)
	x := tabCloseX(m, 1)
	m, _ = upd(m, tea.MouseMsg{
		X:      x,
		Y:      0,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})

	if len(m.sessions) != 1 {
		t.Fatalf("sessions after close = %d, want 1", len(m.sessions))
	}
	if m.active != 0 {
		t.Errorf("active tab after closing active = %d, want 0", m.active)
	}
	if m.input.Value() != "" {
		t.Errorf("composer kept closed tab's draft: %q", m.input.Value())
	}
	if plain := ansiEscape.ReplaceAllString(m.renderTabs(), ""); strings.Contains(plain, "chat 2") {
		t.Errorf("closed tab still rendered: %q", plain)
	}
}

// TestClosingLastTabReturnsToLanding verifies closing the sole tab resets it
// to the landing screen: the close affordance appears on hover, clicking it
// clears the history, empties the composer and brings the landing view back.
func TestClosingLastTabReturnsToLanding(t *testing.T) {
	m := newTestModelInChat()
	m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
		chat.TextBlock{Text: "hello"},
	}})
	m = typeRunes(m, "a draft")

	// The sole tab shows the close affordance while hovered.
	m = hoverTab(m, 0)
	if plain := ansiEscape.ReplaceAllString(m.renderTabs(), ""); !strings.Contains(plain, "chat 1 x") {
		t.Fatalf("hovered sole tab does not show a close control: %q", plain)
	}

	m, _ = upd(m, tea.MouseMsg{
		X:      m.tabWidth(0) - 2,
		Y:      0,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if len(m.sessions) != 1 {
		t.Fatalf("sessions after closing sole tab = %d, want 1", len(m.sessions))
	}
	if !m.activeSession().landing {
		t.Fatal("closing the sole tab did not return to the landing screen")
	}
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Errorf("history after closing sole tab = %d, want 0", got)
	}
	if m.input.Value() != "" {
		t.Errorf("composer kept the closed tab's draft: %q", m.input.Value())
	}
	// The landing view is up: the banner is drawn and the tab strip is hidden
	// again with only one session open.
	if plain := ansiEscape.ReplaceAllString(m.View(), ""); strings.Contains(plain, "chat 1") {
		t.Errorf("tab strip still rendered after closing sole tab: %q", plain)
	}
}

// TestClosingLastTabMidStreamDiscardsEvents drives a real (mock) stream and
// closes the sole tab mid-flight: the stream is cancelled, its events are
// discarded, and the session lands on the landing screen with an empty
// history. A fresh prompt afterwards streams normally again.
func TestClosingLastTabMidStreamDiscardsEvents(t *testing.T) {
	m := New(llm.NewMock(5*time.Millisecond), chat.NewConversation("be helpful"))
	m, _ = upd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = typeRunes(m, "hello")
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.activeSession().streaming {
		t.Fatal("stream not in flight after submit")
	}
	closedGen := m.activeSession().streamGen

	// Click the sole tab's "x" while its stream is in flight.
	m = hoverTab(m, 0)
	m, _ = upd(m, tea.MouseMsg{
		X:      m.tabWidth(0) - 2,
		Y:      0,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if !m.activeSession().landing {
		t.Fatal("closing the sole tab mid-stream did not return to the landing screen")
	}
	if m.activeSession().streaming {
		t.Fatal("session still marked streaming after close")
	}
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Errorf("history after closing mid-stream = %d, want 0", got)
	}

	// An event from the cancelled stream's generation must not reach the
	// conversation, even though the cancelled client may still deliver it.
	before := m.activeSession().convo.Len()
	m, _ = upd(m, eventMsg{id: m.sessions[0].id, gen: closedGen, ev: llm.Event{
		Type: llm.EventToken, Token: "stale",
	}})
	if got := m.activeSession().convo.Len(); got != before {
		t.Errorf("stale event changed history: %d -> %d", before, got)
	}

	// A fresh prompt after the close streams normally again: the session's
	// context was replaced, so the cancelled stream does not poison it.
	m = typeRunes(m, "again")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.activeSession().streaming {
		t.Fatal("still streaming after the follow-up pump")
	}
	if m.activeSession().errText != "" {
		t.Errorf("follow-up stream surfaced an error: %q", m.activeSession().errText)
	}
	if m.activeSession().landing {
		t.Error("follow-up prompt did not end the landing view")
	}
	// History: user "again" plus the streamed reply.
	if got := m.activeSession().convo.Len(); got != 2 {
		t.Errorf("history after follow-up stream = %d messages, want 2", got)
	}
}

// TestClosedSessionEventsAreIgnored verifies stable session ids keep late
// events from a closed tab from landing in another conversation.
func TestClosedSessionEventsAreIgnored(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	closedID := m.sessions[1].id

	m = hoverTab(m, 1)
	x := tabCloseX(m, 1)
	m, _ = upd(m, tea.MouseMsg{
		X:      x,
		Y:      0,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if m.sessionIndex(closedID) >= 0 {
		t.Fatal("session was not closed")
	}

	before := m.activeSession().convo.Len()
	m, _ = upd(m, eventMsg{id: closedID, ev: llm.Event{Type: llm.EventToken, Token: "leak"}})
	if got := m.activeSession().convo.Len(); got != before {
		t.Errorf("late event from closed session changed history: %d -> %d", before, got)
	}
}
