package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// TestLandingViewIsInitialScreen verifies the landing view is the app's first
// screen: it shows the ASCII logo and the composer, and hides the chat layout
// (tab strip, transcript, footer) until the first prompt is submitted.
func TestLandingViewIsInitialScreen(t *testing.T) {
	m := newTestModel()
	if !m.landing {
		t.Fatal("model should start in the landing view")
	}

	plain := ansiEscape.ReplaceAllString(m.View(), "")

	// The logo is drawn: every banner line appears in the view. The rendered
	// lines are padded to their block's width, so the multi-line constant
	// cannot substring-match the view as a whole; check line by line.
	rendered := make(map[string]bool)
	for _, line := range strings.Split(plain, "\n") {
		rendered[strings.TrimSpace(line)] = true
	}
	for _, line := range strings.Split(landingBanner, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !rendered[line] {
			t.Errorf("landing view is missing logo line %q", line)
		}
	}

	// The chat layout must not leak into the landing view.
	for _, hidden := range []string{"chat 1", "backend:", "ready ·"} {
		if strings.Contains(plain, hidden) {
			t.Errorf("landing view shows chat-layout content %q", hidden)
		}
	}

	// The composer is drawn at the landing width, capped to the terminal so it
	// never overflows the screen. Note the textarea's Width() reports the inner
	// content width (SetWidth minus its base-style padding); the rendered view
	// is what carries the width.
	wantComposer := min(landingTextareaWidth+composerAccentWidth, m.width) - composerAccentWidth
	if got := lipgloss.Width(m.input.View()); got != wantComposer {
		t.Errorf("landing composer width = %d, want %d", got, wantComposer)
	}

	// Submitting the first prompt ends the landing view: the chat layout takes
	// over and the logo is gone.
	m = typeRunes(m, "hello")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.landing {
		t.Fatal("model still in the landing view after the first prompt")
	}
	plain = ansiEscape.ReplaceAllString(m.View(), "")
	if strings.Contains(plain, strings.TrimSpace(strings.Split(landingBanner, "\n")[0])) {
		t.Error("banner still rendered after the first prompt")
	}
	if !strings.Contains(plain, "chat 1") {
		t.Error("chat layout missing after the first prompt")
	}
}

// TestLandingComposerWidthFollowsLandingState verifies the composer is drawn at
// the landing width (capped to the terminal) while the landing view is up, and
// at the body width once the chat layout takes over.
func TestLandingComposerWidthFollowsLandingState(t *testing.T) {
	m := newTestModel()
	wantLanding := min(landingTextareaWidth+composerAccentWidth, m.width) - composerAccentWidth
	if got := lipgloss.Width(m.input.View()); got != wantLanding {
		t.Fatalf("landing composer width = %d, want %d", got, wantLanding)
	}

	m = typeRunes(m, "hi")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)

	want := m.bodyInnerWidth() - composerAccentWidth
	if got := lipgloss.Width(m.input.View()); got != want {
		t.Errorf("composer width after landing = %d, want %d", got, want)
	}
}

// TestLandingComposerNeverOverflowsTerminal verifies the landing composer is
// capped to the terminal width: its band never renders wider than the screen, so
// it cannot overflow on narrow terminals. On terminals wide enough to hold the
// full landing width it sits at that width; on narrower ones it shrinks to fit.
func TestLandingComposerNeverOverflowsTerminal(t *testing.T) {
	for _, width := range []int{20, 40, 79, 80, 120, 121, 122, 160, 200} {
		m := newTestModelSized(width)
		want := min(landingTextareaWidth+composerAccentWidth, width)
		if got := m.landingComposerBandWidth(); got != want {
			t.Errorf("width %d: landing composer band = %d, want %d", width, got, want)
		}
		if got := m.landingComposerBandWidth(); got > width {
			t.Errorf("width %d: landing composer band %d overflows the terminal", width, got)
		}
		if got := lipgloss.Width(m.renderComposer(m.landingComposerBandWidth())); got != want {
			t.Errorf("width %d: rendered composer = %d, want %d", width, got, want)
		}
	}
}

// TestLandingComposerMatchesChatComposerStyle verifies the landing view's
// composer carries the chat composer's styling: the flush-left accent glyph and
// the composer band background, drawn at the fixed landing width.
func TestLandingComposerMatchesChatComposerStyle(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		m := newTestModel()
		landing := m.renderComposer(landingTextareaWidth + composerAccentWidth)
		inChat := newTestModelInChat().renderInput()

		for name, out := range map[string]string{"landing": landing, "chat": inChat} {
			plain := ansiEscape.ReplaceAllString(out, "")
			for i, line := range strings.Split(plain, "\n") {
				if !strings.HasPrefix(line, "▌ ") {
					t.Errorf("%s composer line %d is missing the accent or its text padding: %q", name, i, line)
				}
			}
			if bg := backgroundSeq(colorInputBg); !strings.Contains(out, bg) {
				t.Errorf("%s composer does not paint the band background", name)
			}
		}

		// The landing composer is drawn at the fixed landing width; the chat
		// composer fills the body width.
		if got, want := lipgloss.Width(landing), landingTextareaWidth+composerAccentWidth; got != want {
			t.Errorf("landing composer width = %d, want %d", got, want)
		}
		if got, want := lipgloss.Width(inChat), newTestModelInChat().bodyInnerWidth(); got != want {
			t.Errorf("chat composer width = %d, want %d", got, want)
		}

		// The accent reaches the screen: the landing view shows the accented
		// composer, not a bare textarea.
		if plain := ansiEscape.ReplaceAllString(m.View(), ""); !strings.Contains(plain, "▌") {
			t.Error("landing view does not show the composer accent")
		}
	})
}

// TestLandingViewFitsWindow verifies the landing view fills exactly the window:
// it is centred vertically with blank rows above and below, and never overflows
// the screen height.
func TestLandingViewFitsWindow(t *testing.T) {
	m := newTestModel()
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")
	if len(lines) != m.height {
		t.Fatalf("landing view has %d rows, want the window height %d", len(lines), m.height)
	}

	// The content block is centred: blank rows sit above and below it, and the
	// first content row is not the first screen row.
	first := -1
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			first = i
			break
		}
	}
	if first <= 0 {
		t.Errorf("landing content starts at row %d, want it centred below blank rows", first)
	}
}

// TestLandingViewHorizontalCentring verifies the landing blocks are centred on
// the screen horizontally. The banner is the block narrow enough to centre on
// the test screen (the composer and legend bands fill it), so it pins the
// centring: every banner row starts at the block's centred left edge plus that
// row's own indent in the art.
func TestLandingViewHorizontalCentring(t *testing.T) {
	m := newTestModel()
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")

	blockWidth := 0
	for _, line := range strings.Split(landingBanner, "\n") {
		blockWidth = max(blockWidth, lipgloss.Width(line))
	}
	edge := (m.width - blockWidth) / 2

	for _, art := range strings.Split(landingBanner, "\n") {
		indent := lipgloss.Width(art) - lipgloss.Width(strings.TrimLeft(art, " "))
		want := edge + indent
		found := false
		for _, line := range lines {
			if strings.TrimSpace(line) != strings.TrimSpace(art) {
				continue
			}
			got := lipgloss.Width(line) - lipgloss.Width(strings.TrimLeft(line, " "))
			if got != want {
				t.Errorf("banner row %q starts at column %d, want %d", art, got, want)
			}
			found = true
			break
		}
		if !found {
			t.Errorf("banner row %q missing from the landing view", art)
		}
	}
}

// TestLandingComposerIsHorizontallyCentred verifies the landing composer's
// textarea is the centred element: it sits with equal margins on both sides of
// the screen on even-width terminals, and within one column on odd-width ones
// (an 80-column box cannot split an odd screen exactly). The accent column is
// chrome that consumes one column of the left margin, so centring the
// accent+textarea block centres the textarea itself.
func TestLandingComposerIsHorizontallyCentred(t *testing.T) {
	for _, width := range []int{100, 120, 161, 200} {
		m := newTestModelSized(width)
		plain := ansiEscape.ReplaceAllString(m.View(), "")
		band := m.landingComposerBandWidth()
		if band != landingTextareaWidth+composerAccentWidth {
			t.Fatalf("width %d: composer band = %d, want %d", width, band, landingTextareaWidth+composerAccentWidth)
		}

		// The focus accent "▌" is the composer block's leftmost column; the
		// landing view always focuses the input and the logo art contains no
		// accent glyph, so the first one found marks the composer's left edge.
		accentCol := -1
		for _, line := range strings.Split(plain, "\n") {
			if col := strings.Index(line, "▌"); col >= 0 {
				accentCol = col
				break
			}
		}
		if accentCol < 0 {
			t.Fatalf("width %d: composer accent missing from the landing view", width)
		}

		// The textarea's own margins, excluding the accent column.
		left, right := accentCol+1, width-accentCol-band
		want := 0
		if width%2 != 0 {
			want = 1
		}
		got := left - right
		if got < 0 {
			got = -got
		}
		if got != want {
			t.Errorf("width %d: textarea margins left=%d right=%d differ by %d, want %d", width, left, right, got, want)
		}
	}
}

// TestLandingViewPaintsMarginsWithAppBackground verifies that every row of the
// landing view explicitly paints the app background, including the centring
// margins that flank the banner, composer, and legend. Unstyled margin spaces
// inherit whatever SGR state the preceding row left active, which made the
// regions beside a centred block render in inconsistent colours (the band
// colour bleeding into some rows' margins, the app background into others).
func TestLandingViewPaintsMarginsWithAppBackground(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		bg := backgroundSeq(colorBg)
		if bg == "" {
			t.Fatal("ANSI256 profile produced no background sequence")
		}
		// Widths above the composer band leave centring margins beside the
		// blocks; a width below it exercises the clipped case.
		for _, width := range []int{100, 122, 160, 200} {
			m := newTestModelSized(width)
			for i, line := range strings.Split(m.View(), "\n") {
				if !strings.Contains(line, bg) {
					t.Errorf("width %d: landing row %d does not paint the app background: %q", width, i, line)
				}
			}
		}
	})
}

// TestLandingViewKeepsDraftPerTab verifies the composer draft survives the
// landing view: typing before the first prompt is not lost when the chat layout
// takes over, and a new tab starts with an empty composer.
func TestLandingViewKeepsDraftPerTab(t *testing.T) {
	m := newTestModel()
	m = typeRunes(m, "draft before first prompt")

	// ctrl+t adds a tab; the new tab's composer is empty even though the first
	// tab still holds its draft.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if got := m.input.Value(); got != "" {
		t.Errorf("new tab composer = %q, want empty", got)
	}
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlLeft})
	if got := m.input.Value(); got != "draft before first prompt" {
		t.Errorf("first tab draft = %q, want it preserved", got)
	}
}

// TestLandingViewIgnoresEmptySubmit verifies an empty composer does not end the
// landing view: enter on empty text is a no-op.
func TestLandingViewIgnoresEmptySubmit(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.landing {
		t.Error("empty submit ended the landing view")
	}
	if m.activeSession().convo.Len() != 0 {
		t.Error("empty submit changed the conversation")
	}
}

// TestLandingViewSlashCommandsStillWork verifies the slash-command menu works
// on the landing view: typing "/" opens it and enter runs the highlighted
// command, while the landing view stays up until the first prompt is submitted.
func TestLandingViewSlashCommandsStillWork(t *testing.T) {
	m := newTestModel()
	// The slash menu opens on the landing view just as it does in the chat.
	m = typeRunes(m, "/clear")
	if !m.slashMenuOpen() {
		t.Fatal("slash menu did not open on the landing view")
	}

	// Enter runs the highlighted command; the landing view stays up because no
	// prompt has been submitted yet.
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if m.slashMenuOpen() {
		t.Error("slash menu still open after running the command")
	}
	if got := m.activeSession().convo.Len(); got != 0 {
		t.Errorf("/clear from the landing view left %d messages", got)
	}
	if !m.landing {
		t.Error("running a slash command ended the landing view")
	}
}

// TestLandingViewPaletteWorks verifies the command palette opens over the
// landing view: ctrl+p draws the dialog centred on top of it.
func TestLandingViewPaletteWorks(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.open {
		t.Fatal("ctrl+p did not open the palette on the landing view")
	}
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	// The palette's search line shows the placeholder under its block cursor.
	if !strings.Contains(plain, paletteSearchPlaceholder[1:]) {
		t.Error("palette dialog is not drawn over the landing view")
	}
	// The landing view content is still behind the dialog: the banner's top
	// rows sit above the dialog and stay visible.
	if !strings.Contains(plain, strings.TrimSpace(strings.Split(landingBanner, "\n")[0])) {
		t.Error("landing view content disappeared behind the palette")
	}
}

// TestLandingViewTranscriptFocusKeepsViewSized verifies that moving focus to
// the transcript (tab) while the landing view is up does not overflow the
// screen: the landing view keeps filling exactly the window.
func TestLandingViewTranscriptFocusKeepsViewSized(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.focusInput {
		t.Error("tab did not move focus to the transcript")
	}
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	if lines := strings.Split(plain, "\n"); len(lines) != m.height {
		t.Errorf("landing view has %d rows after tab, want the window height %d", len(lines), m.height)
	}
}
