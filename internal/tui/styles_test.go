package tui

import (
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"go-promptly/internal/chat"
)

// withColorProfile runs fn with the renderer forced to the given profile,
// restoring the previous one afterwards.
func withColorProfile(t *testing.T, p termenv.Profile, fn func()) {
	t.Helper()
	prev := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(p)
	defer lipgloss.SetColorProfile(prev)
	fn()
}

// TestComposerStylesPaintBandBackground ensures the textarea itself carries
// the composer background on its base style. Otherwise its per-span ANSI
// resets wipe the outer band and the middle of the composer falls back to the
// terminal's default colour.
func TestComposerStylesPaintBandBackground(t *testing.T) {
	focused, blurred := composerStyles()
	for name, style := range map[string]func() lipgloss.TerminalColor{
		"focused": func() lipgloss.TerminalColor { return focused.Base.GetBackground() },
		"blurred": func() lipgloss.TerminalColor { return blurred.Base.GetBackground() },
	} {
		if got := style(); got != colorInputBg {
			t.Errorf("%s Base background = %v, want %v", name, got, colorInputBg)
		}
	}
	// CursorLine and EndOfBuffer must not paint their own background; they
	// inherit Base so the whole composer shares the band colour.
	if _, ok := focused.CursorLine.GetBackground().(lipgloss.NoColor); !ok {
		t.Errorf("focused CursorLine background = %v, want inherited", focused.CursorLine.GetBackground())
	}
	if _, ok := blurred.CursorLine.GetBackground().(lipgloss.NoColor); !ok {
		t.Errorf("blurred CursorLine background = %v, want inherited", blurred.CursorLine.GetBackground())
	}
}

// TestComposerBandHasNoUnstyledGaps renders the composer and checks that no
// run of spaces follows an ANSI reset without the background being re-applied.
// The viewport pads short placeholder lines with unstyled spaces, which used
// to leave the terminal's default background showing through inside the band.
func TestComposerBandHasNoUnstyledGaps(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		out := m.renderInput()
		if gap := regexp.MustCompile("\x1b\\[0m +").FindString(out); gap != "" {
			t.Errorf("composer has unstyled gap after reset: %q", gap)
		}
		if !strings.HasSuffix(out, "\x1b[0m") {
			t.Error("composer band does not end with a reset")
		}
	})
}

// TestComposerAccentIsFlushLeft verifies the focused composer's left accent
// starts in the first column, with no composer background visible to its left,
// and that the input band starts immediately after the accent.
func TestComposerAccentIsFlushLeft(t *testing.T) {
	m := newTestModelInChat()
	plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.renderInput(), "")
	for i, line := range strings.Split(plain, "\n") {
		if !strings.HasPrefix(line, "▌ ") {
			t.Errorf("composer line %d is missing the accent or its text padding: %q", i, line)
		}
	}
	// The textarea's width includes its horizontal padding; with the accent
	// added it should exactly fill the body.
	if got, want := lipgloss.Width(m.input.View()), m.bodyInnerWidth()-composerAccentWidth; got != want {
		t.Errorf("textarea width = %d, want %d", got, want)
	}
}

// TestUserMessagesUseComposerBox verifies user turns reuse the composer band:
// a flush left accent, the input background, and padded text. Assistant turns
// stay unboxed.
func TestUserMessagesUseComposerBox(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
			chat.TextBlock{Text: "hello there"},
		}})
		m.activeSession().convo.Add(chat.Message{Role: chat.RoleAssistant, Blocks: []chat.Block{
			chat.TextBlock{Text: "hi back"},
		}})

		width := m.bodyInnerWidth()
		out := renderTranscript(m.activeSession().convo, false, "", width, m.currentAgent().Accent)
		if bg := backgroundSeq(colorInputBg); !strings.Contains(out, bg) {
			t.Fatal("user message does not paint the composer band background")
		}

		plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(out, "")
		lines := strings.Split(plain, "\n")
		var userLine, assistantLine string
		userIdx := -1
		for i, line := range lines {
			switch {
			case strings.Contains(line, "hello there"):
				userLine, userIdx = line, i
			case strings.Contains(line, "hi back"):
				assistantLine = line
			}
		}
		if userLine == "" || assistantLine == "" {
			t.Fatalf("missing rendered messages:\n%s", plain)
		}
		if !strings.HasPrefix(userLine, "▌ ") {
			t.Errorf("user line missing accent and text padding: %q", userLine)
		}
		if got := lipgloss.Width(userLine); got != width {
			t.Errorf("user box width = %d, want %d", got, width)
		}
		// The composer pads its text vertically; user turns must match so the
		// text has the same breathing room inside the band.
		for _, i := range []int{userIdx - composerVerticalPadding, userIdx + composerVerticalPadding} {
			if i < 0 || i >= len(lines) {
				t.Fatalf("missing vertical padding line %d for user message:\n%s", i, plain)
			}
			if !strings.HasPrefix(lines[i], "▌ ") || strings.TrimSpace(strings.TrimPrefix(lines[i], "▌")) != "" {
				t.Errorf("user message line %d is not blank padding: %q", i, lines[i])
			}
		}
		if strings.Contains(assistantLine, "▌") {
			t.Errorf("assistant line should not be boxed: %q", assistantLine)
		}
	})
}

// TestAssistantMessagesHaveHorizontalPadding verifies assistant content has no
// role label and keeps breathing room on both sides: a left inset and a
// narrower wrap width so text does not reach the transcript edge.
func TestAssistantMessagesHaveHorizontalPadding(t *testing.T) {
	msg := chat.Message{Role: chat.RoleAssistant, Blocks: []chat.Block{
		chat.TextBlock{Text: "first\nsecond"},
	}}
	wrap := lipgloss.NewStyle().Width(40)
	plain := ansiEscape.ReplaceAllString(strings.Join(renderMessage(msg, wrap, false), "\n"), "")

	lines := strings.Split(plain, "\n")
	if len(lines) < 2 {
		t.Fatalf("rendered assistant message has %d lines, want at least 2:\n%s", len(lines), plain)
	}
	pad := strings.Repeat(" ", assistantHPadding)
	if want := pad + "first"; !strings.HasPrefix(lines[0], want) {
		t.Errorf("assistant first line = %q, want prefix %q", lines[0], want)
	}
	if want := pad + "second"; !strings.HasPrefix(lines[1], want) {
		t.Errorf("assistant continuation = %q, want prefix %q", lines[1], want)
	}
	if strings.Contains(plain, "ai  ›") {
		t.Errorf("assistant message still shows its role label:\n%s", plain)
	}

	// Wrapped text must stop assistantHPadding columns before the right edge.
	width := 60
	long := strings.Repeat("word ", 30)
	wrapped := renderMessage(chat.Message{Role: chat.RoleAssistant, Blocks: []chat.Block{
		chat.TextBlock{Text: long},
	}}, lipgloss.NewStyle().Width(width-assistantHPadding*2), false)
	for i, line := range wrapped {
		if got := lipgloss.Width(line); got > width-assistantHPadding {
			t.Errorf("assistant line %d width = %d, want <= %d", i, got, width-assistantHPadding)
		}
	}
}

// TestHelpStylesKeysAndDescriptions verifies the footer key hints use a white
// command and a slightly darker description.
func TestHelpStylesKeysAndDescriptions(t *testing.T) {
	if got := styleHelpKey.GetForeground(); got != colorHelpKey {
		t.Errorf("help key foreground = %v, want %v", got, colorHelpKey)
	}
	if !styleHelpKey.GetBold() {
		t.Error("help key is not bold")
	}
	if got := styleHelpDesc.GetForeground(); got != colorHelpDesc {
		t.Errorf("help description foreground = %v, want %v", got, colorHelpDesc)
	}
	if colorHelpKey == colorHelpDesc {
		t.Error("help key and description should use different colours")
	}

	withColorProfile(t, termenv.ANSI256, func() {
		out := newTestModel().renderHelp(200)
		if !strings.Contains(out, styleHelpKey.Render("ctrl+p")) {
			t.Errorf("help does not style the command white: %q", out)
		}
		if !strings.Contains(out, styleHelpDesc.Render("commands")) {
			t.Errorf("help does not style the description darker: %q", out)
		}
	})
}

// TestTranscriptHasVerticalPadding verifies the scrolling transcript keeps a
// blank row above the first message and below the last line, so content is not
// flush against the tab strip or composer.
func TestTranscriptHasVerticalPadding(t *testing.T) {
	m := newTestModel()
	m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
		chat.TextBlock{Text: "hello"},
	}})

	out := renderTranscript(m.activeSession().convo, false, "", m.bodyInnerWidth(), m.currentAgent().Accent)
	plain := ansiEscape.ReplaceAllString(out, "")
	lines := strings.Split(plain, "\n")

	if len(lines) < transcriptVPadding*2+1 {
		t.Fatalf("transcript has %d lines, want at least %d:\n%s", len(lines), transcriptVPadding*2+1, plain)
	}
	for i := range transcriptVPadding {
		if lines[i] != "" {
			t.Errorf("transcript top padding line %d = %q, want blank", i, lines[i])
		}
	}
	for i := len(lines) - transcriptVPadding; i < len(lines); i++ {
		if lines[i] != "" {
			t.Errorf("transcript bottom padding line %d = %q, want blank", i, lines[i])
		}
	}
	if first := lines[transcriptVPadding]; !strings.HasPrefix(first, "▌") {
		t.Errorf("first message does not follow the top padding: %q", first)
	}
}

// TestStreamingIndicatorUnderLatestMessage verifies the animated streaming
// marker hangs directly beneath the latest message, inset like an assistant
// response, rather than being pinned to the bottom of the chat. The footer
// keeps its own status spinner at the bottom-left of the app.
func TestStreamingIndicatorUnderLatestMessage(t *testing.T) {
	m := newTestModelInChat()
	m.activeSession().convo.Add(chat.Message{Role: chat.RoleAssistant, Blocks: []chat.Block{
		chat.TextBlock{Text: "a streamed reply"},
	}})
	m.activeSession().streaming = true
	m.refreshTranscript()

	spinner := ansiEscape.ReplaceAllString(m.spinner.View(), "")
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")

	messageIdx, composerIdx, transcriptIdx, footerIdx := -1, -1, -1, -1
	for i, line := range lines {
		switch {
		case strings.Contains(line, "a streamed reply"):
			messageIdx = i
		case composerIdx < 0 && strings.Contains(line, "▌"):
			// The composer band is the only accented box here (this test has
			// no user turns, which share the accent), so its first accented
			// line is the top of the band.
			composerIdx = i
		}
		if strings.Contains(line, "streaming…") {
			if i < composerIdx || (composerIdx < 0 && transcriptIdx < 0) {
				transcriptIdx = i
			} else {
				footerIdx = i
			}
		}
	}
	if messageIdx < 0 || composerIdx < 0 {
		t.Fatalf("missing message or composer in view:\n%s", plain)
	}
	if transcriptIdx != messageIdx+1 {
		t.Fatalf("transcript indicator line = %d, want %d (directly under the message):\n%s", transcriptIdx, messageIdx+1, plain)
	}
	if footerIdx < composerIdx {
		t.Errorf("footer indicator line = %d, want below the composer (%d)", footerIdx, composerIdx)
	}

	// The indicator shares the assistant response inset: body padding plus
	// assistantHPadding on the left, with no role label.
	leading := func(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }
	if got, want := leading(lines[messageIdx]), leading(lines[transcriptIdx]); got != want {
		t.Errorf("indicator indent = %d, want assistant indent %d", want, got)
	}
	if !strings.HasPrefix(lines[transcriptIdx], strings.Repeat(" ", leading(lines[messageIdx]))+spinner) {
		t.Errorf("indicator is not aligned with assistant text: %q", lines[transcriptIdx])
	}

	// Once the stream ends the indicator disappears from the transcript.
	m.activeSession().streaming = false
	m.refreshTranscript()
	out := ansiEscape.ReplaceAllString(m.View(), "")
	if strings.Contains(out, "streaming…") {
		t.Errorf("indicator still shown after stream ended:\n%s", out)
	}
}

// TestStreamingFooterShowsEscInterruptLegend verifies the footer's bottom-left
// streaming status carries the "esc interrupt" command legend to the right of
// the animated indicator, and that it disappears once the stream ends.
func TestStreamingFooterShowsEscInterruptLegend(t *testing.T) {
	m := newTestModelInChat()
	m.activeSession().streaming = true

	plain := ansiEscape.ReplaceAllString(m.renderFooter(m.bodyInnerWidth()), "")
	if !strings.Contains(plain, "esc interrupt") {
		t.Errorf("streaming footer missing the esc interrupt legend: %q", plain)
	}
	// The legend sits to the right of the streaming status text, which itself
	// follows the spinner.
	statusIdx := strings.Index(plain, "streaming…")
	legendIdx := strings.Index(plain, "esc interrupt")
	if statusIdx < 0 || legendIdx <= statusIdx {
		t.Errorf("legend not placed right of the streaming status: %q", plain)
	}

	m.activeSession().streaming = false
	plain = ansiEscape.ReplaceAllString(m.renderFooter(m.bodyInnerWidth()), "")
	if strings.Contains(plain, "esc interrupt") {
		t.Errorf("legend still shown after the stream ended: %q", plain)
	}
}

// TestStreamingTabsShowLeftIndicator verifies tabs in a streaming state show
// an indicator to the left of their label, while idle tabs do not, and that the
// indicator does not change the tab width (so the "+" control stays put).
func TestStreamingTabsShowLeftIndicator(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT}) // two tabs, second active

	spinner := ansiEscape.ReplaceAllString(m.spinner.View(), "")
	idleWidth := m.tabWidth(1)

	m.sessions[0].streaming = true
	if got := ansiEscape.ReplaceAllString(m.tabText(0), ""); !strings.HasPrefix(got, spinner) {
		t.Errorf("streaming tab does not show a leading indicator: %q", got)
	}
	if got := ansiEscape.ReplaceAllString(m.tabText(1), ""); strings.HasPrefix(got, spinner) {
		t.Errorf("idle tab shows a streaming indicator: %q", got)
	}
	if got := m.tabWidth(0); got != idleWidth {
		t.Errorf("streaming indicator changed tab width: got %d, want %d", got, idleWidth)
	}

	plain := ansiEscape.ReplaceAllString(m.renderTabs(), "")
	if !strings.Contains(plain, spinner+"chat 1") {
		t.Errorf("tab strip missing indicator before streaming tab: %q", plain)
	}
	if strings.Contains(plain, spinner+"chat 2") {
		t.Errorf("tab strip shows indicator before idle tab: %q", plain)
	}
}

// TestViewPaintsPureBlackBackground verifies the full screen is painted with
// the pure black background, including across child-view ANSI resets.
func TestViewPaintsPureBlackBackground(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		bg := backgroundSeq(colorBg)
		if bg == "" {
			t.Fatal("no background sequence for colorBg")
		}
		out := m.View()
		if !strings.HasPrefix(out, bg) {
			t.Errorf("view does not start with the black background: %q", out[:min(len(out), 40)])
		}
		if gap := regexp.MustCompile("\x1b\\[0m +").FindString(out); gap != "" {
			t.Errorf("view has unstyled gap after reset: %q", gap)
		}
		if !strings.HasSuffix(out, "\x1b[0m") {
			t.Error("view does not end with a reset")
		}
	})
}

// TestTabsRenderWithAddButtonAndComposerBackground verifies the top strip
// shows one tab per session, a trailing "+" control, and that the active tab
// uses the same background colour as the composer.
func TestTabsRenderWithAddButtonAndComposerBackground(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})

		if got := styleTabActive.GetBackground(); got != colorInputBg {
			t.Errorf("active tab background = %v, want composer background %v", got, colorInputBg)
		}

		out := m.renderTabs()
		plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(out, "")
		first := strings.Index(plain, "chat 1")
		second := strings.Index(plain, "chat 2")
		plus := strings.Index(plain, "+")
		if first < 0 || second < 0 || plus < 0 {
			t.Fatalf("tab strip missing tabs or add button: %q", plain)
		}
		if !(first < second && second < plus) {
			t.Errorf("tabs and add button out of order: %q", plain)
		}
		if bg := backgroundSeq(colorInputBg); !strings.Contains(out, bg) {
			t.Error("active tab does not paint the composer background")
		}
	})
}
