package tui

import (
	"os/exec"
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
	if !m.activeSession().landing {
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
	for _, hidden := range []string{"chat 1", "backend:"} {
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
	if m.activeSession().landing {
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

// TestLandingComposerPlaceholder verifies the landing view's composer carries
// the placeholder hint while it is empty, and that the hint is landing-only:
// the chat composer shows no placeholder, typing over the hint replaces it, and
// erasing the text completely returns the hint.
func TestLandingComposerPlaceholder(t *testing.T) {
	m := newTestModel()
	// The landing composer shows the hint while empty.
	plain := ansiEscape.ReplaceAllString(m.renderComposer(m.landingComposerBandWidth()), "")
	if !strings.Contains(plain, landingComposerPlaceholder) {
		t.Errorf("landing composer is missing the placeholder %q: %q", landingComposerPlaceholder, plain)
	}

	// Typing over the hint replaces it: the placeholder is gone once the
	// composer holds text.
	m = typeRunes(m, "x")
	plain = ansiEscape.ReplaceAllString(m.renderComposer(m.landingComposerBandWidth()), "")
	if strings.Contains(plain, landingComposerPlaceholder) {
		t.Error("landing composer still shows the placeholder after typing")
	}

	// Erasing the text completely returns the hint: the placeholder tracks
	// the composer's emptiness, so it reappears once the value is empty
	// again — in the composer band and in the full landing view.
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if got := m.input.Value(); got != "" {
		t.Fatalf("composer value after erase = %q, want empty", got)
	}
	plain = ansiEscape.ReplaceAllString(m.renderComposer(m.landingComposerBandWidth()), "")
	if !strings.Contains(plain, landingComposerPlaceholder) {
		t.Error("landing composer is missing the placeholder after erasing the text")
	}
	plain = ansiEscape.ReplaceAllString(m.View(), "")
	if !strings.Contains(plain, landingComposerPlaceholder) {
		t.Error("landing view is missing the placeholder after erasing the text")
	}

	// The hint is landing-only: the chat composer carries no placeholder.
	inChat := newTestModelInChat()
	plain = ansiEscape.ReplaceAllString(inChat.renderInput(), "")
	if strings.Contains(plain, landingComposerPlaceholder) {
		t.Error("chat composer shows the landing placeholder")
	}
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
// (an even-width box cannot split an odd screen exactly). The accent column is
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
	if !m.activeSession().landing {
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
	if !m.activeSession().landing {
		t.Error("running a slash command ended the landing view")
	}
}

// TestLandingSlashMenuOverlaysBanner verifies the slash menu opens over the
// banner instead of pushing it up: the view keeps exactly the window height
// whether the menu is closed or open, so nothing shifts, the banner is covered
// by the menu, the menu's entries are drawn, and the banner stays centred on
// the screen horizontally.
func TestLandingSlashMenuOverlaysBanner(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		m := newTestModelSized(width)
		closed := strings.Split(ansiEscape.ReplaceAllString(m.View(), ""), "\n")
		if len(closed) != m.height {
			t.Fatalf("width %d: closed landing view has %d rows, want the window height %d", width, len(closed), m.height)
		}

		for _, filter := range []string{"/", "/c", "/q"} {
			// A fresh model per filter: the textarea's value is shared between
			// model copies (bubbles keeps it in a slice), so typing into one
			// copy leaks into the base model otherwise.
			m := newTestModelSized(width)
			open := typeRunes(m, filter)
			if !open.slashMenuOpen() {
				t.Fatalf("width %d: filter %q did not open the slash menu", width, filter)
			}
			plain := ansiEscape.ReplaceAllString(open.View(), "")
			lines := strings.Split(plain, "\n")

			// The view must not shift: the menu overlays the banner, so the
			// landing view is exactly as tall as it is with the menu closed.
			if len(lines) != m.height {
				t.Errorf("width %d: filter %q: landing view has %d rows with the menu open, want %d", width, filter, len(lines), m.height)
			}

			// The menu is drawn over the banner's bottom rows: every matching
			// entry appears, the banner's bottom row is covered by the menu,
			// and the banner's top rows stay visible above it — the banner is
			// never replaced or made to disappear.
			for _, cmd := range open.filteredSlashCommands() {
				if !strings.Contains(plain, cmd.name) {
					t.Errorf("width %d: filter %q: menu entry %q missing from the view", width, filter, cmd.name)
				}
			}
			bannerArt := strings.Split(landingBanner, "\n")
			rendered := make(map[string]bool)
			for _, line := range lines {
				rendered[strings.TrimSpace(line)] = true
			}
			if !rendered[strings.TrimSpace(bannerArt[0])] {
				t.Errorf("width %d: filter %q: the banner's top row disappeared while the menu is open", width, filter)
			}
			if rendered[strings.TrimSpace(bannerArt[len(bannerArt)-1])] {
				t.Errorf("width %d: filter %q: the banner's bottom row should be covered by the menu", width, filter)
			}

			// The banner keeps its horizontal centre: every banner row that
			// stays visible starts at the same column whether the menu is
			// closed or open. The title zone centres each row group by its
			// own width (see landingTitleBlock); centring the zone as one
			// block sized to the menu band would push the banner off-centre.
			menuRows := min(len(open.filteredSlashCommands()), slashMenuVisibleRows)
			cover := min(len(bannerArt), menuRows)
			leadBy := func(lines []string) map[string]int {
				leads := make(map[string]int, len(lines))
				for _, line := range lines {
					key := strings.TrimSpace(line)
					if _, ok := leads[key]; !ok {
						leads[key] = lipgloss.Width(line) - lipgloss.Width(strings.TrimLeft(line, " "))
					}
				}
				return leads
			}
			closedLeads, openLeads := leadBy(closed), leadBy(lines)
			for i := 0; i < len(bannerArt)-cover; i++ {
				key := strings.TrimSpace(bannerArt[i])
				want, ok := closedLeads[key]
				if !ok {
					t.Fatalf("width %d: filter %q: banner row %d missing from the closed view", width, filter, i)
				}
				got, ok := openLeads[key]
				if !ok {
					t.Errorf("width %d: filter %q: banner row %d disappeared while the menu is open", width, filter, i)
					continue
				}
				if got != want {
					t.Errorf("width %d: filter %q: banner row %d starts at column %d with the menu open, want %d (its column with the menu closed)", width, filter, i, got, want)
				}
			}

			// The legend keeps its place: it sits the same distance from the
			// bottom of the view whether the menu is closed or open. The
			// separator between the title block and the composer is kept in
			// both states — painted with the composer band colour while the
			// menu is open, so the menu sits flush against the composer — so
			// the centred block is always the same height and nothing moves.
			legendRow := func(lines []string) int {
				for i := len(lines) - 1; i >= 0; i-- {
					if strings.Contains(lines[i], "ctrl+p commands") {
						return i
					}
				}
				return -1
			}
			if got, want := legendRow(lines), legendRow(closed); got != want {
				t.Errorf("width %d: filter %q: legend row = %d with the menu open, want %d", width, filter, got, want)
			}
		}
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

// TestLandingViewShowsVersionAtBottomRight verifies the application version is
// stamped at the bottom-right corner of the landing screen: the row
// cornerBottomPadding rows above the view's bottom ends with the stamp, inset
// from the screen's right edge by cornerPadding, and the view still fills
// exactly the window. The stamp belongs to the landing screen alone — it is gone
// once the chat layout takes over.
func TestLandingViewShowsVersionAtBottomRight(t *testing.T) {
	m := newTestModel()
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")

	if len(lines) != m.height {
		t.Fatalf("landing view has %d rows, want the window height %d", len(lines), m.height)
	}
	stampRow := lines[len(lines)-1-cornerBottomPadding]
	if got := lipgloss.Width(stampRow); got != m.width {
		t.Errorf("version row width = %d, want the screen width %d", got, m.width)
	}
	// The stamp ends cornerPadding cells short of the screen's right edge, so
	// the plain stamp row ends with the stamp followed by that many blank cells.
	if want := "v" + version + strings.Repeat(" ", cornerPadding); !strings.HasSuffix(stampRow, want) {
		t.Errorf("landing view's version row = %q, want it to end with %q", stampRow, want)
	}
	// The bottom padding keeps the stamp off the view's last row: the stamp must
	// not sit flush against the screen's bottom edge.
	if last := lines[len(lines)-1]; strings.Contains(last, "v"+version) {
		t.Errorf("version stamp sits on the bottom row = %q, want %d blank rows beneath it", last, cornerBottomPadding)
	}

	// The stamp's cells carry the app background, not the terminal's default:
	// its sequence must set foreground and background together. A
	// foreground-only style would leave the stamp on whatever background the
	// terminal defaults to, which need not match the screen. lipgloss folds
	// both parameters into one SGR sequence, so match the background
	// parameters rather than a standalone background sequence.
	withColorProfile(t, termenv.ANSI256, func() {
		bg := backgroundSeq(colorBg)
		if bg == "" {
			t.Fatal("ANSI256 profile produced no background sequence")
		}
		if !strings.Contains(styleCornerStamp.Render("v"+version), strings.TrimPrefix(bg, "\x1b[")) {
			t.Error("version stamp does not paint the app background")
		}
	})

	// The stamp is landing-screen only: submitting the first prompt hands the
	// screen to the chat layout, which does not show it.
	m = typeRunes(m, "hello")
	m, cmd := upd(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pump(t, m, cmd)
	if plain := ansiEscape.ReplaceAllString(m.View(), ""); strings.Contains(plain, "v"+version) {
		t.Error("chat layout shows the version stamp")
	}
}

// TestLandingViewShowsWorkspaceInLegendLine verifies the workspace label (the
// current working directory and, inside a git repository, its branch) shares
// the key-hint legend line beneath the composer: it sits at the band's left
// edge — the textarea's bottom-left — opposite the right-aligned hints, and the
// view still fills exactly the window. The chat layout carries the same label
// as the footer's idle status (see TestChatFlowHeadless).
func TestLandingViewShowsWorkspaceInLegendLine(t *testing.T) {
	label := workspaceLabel()
	if label == "" {
		t.Skip("no workspace label: the working directory is unavailable")
	}
	m := newTestModel()
	plain := ansiEscape.ReplaceAllString(m.View(), "")
	lines := strings.Split(plain, "\n")

	if len(lines) != m.height {
		t.Fatalf("landing view has %d rows, want the window height %d", len(lines), m.height)
	}

	// The legend line carries both the workspace label and the key hints.
	legend := -1
	for i, line := range lines {
		if strings.Contains(line, "ctrl+p commands") {
			legend = i
			break
		}
	}
	if legend < 0 {
		t.Fatal("landing view is missing the key-hint legend line")
	}
	line := lines[legend]
	if !strings.Contains(line, label) {
		t.Errorf("legend line %q is missing the workspace label", line)
	}

	// The label sits at the composer band's left edge: the plain line begins
	// with the band's centring margin, then the label.
	band := m.landingComposerBandWidth()
	if got, want := strings.Index(line, label), (m.width-band)/2; got != want {
		t.Errorf("workspace label starts at column %d, want the band's left edge %d", got, want)
	}
}

// TestAbbreviateHome verifies the home-directory abbreviation: a leading
// home-directory prefix becomes ~, the home directory itself becomes ~, and
// paths outside the home directory (even ones sharing its prefix) are left
// untouched.
func TestAbbreviateHome(t *testing.T) {
	t.Setenv("HOME", "/home/test")
	for _, tc := range []struct{ in, want string }{
		{"/home/test/dev/app", "~/dev/app"},
		{"/home/test", "~"},
		{"/home/testing/app", "/home/testing/app"},
		{"/var/tmp", "/var/tmp"},
	} {
		if got := abbreviateHome(tc.in); got != tc.want {
			t.Errorf("abbreviateHome(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestWorkspaceLabelFor verifies the workspace label's format: outside a git
// repository the label is the bare (abbreviated) directory path; inside one it
// carries ":<branch>". A detached HEAD has no branch, so the label falls back
// to the bare path.
func TestWorkspaceLabelFor(t *testing.T) {
	t.Setenv("HOME", "/home/test")

	// Outside a git repository: the bare abbreviated path.
	plain := "/home/test/dev/app"
	if got, want := workspaceLabelFor(plain), "~/dev/app"; got != want {
		t.Errorf("workspaceLabelFor(%q) = %q, want %q", plain, got, want)
	}

	// Inside a git repository: the path plus ":branch". The branch is named
	// even before the repository's first commit.
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "feature-x", ".")
	if got, want := workspaceLabelFor(dir), abbreviateHome(dir)+":feature-x"; got != want {
		t.Errorf("workspaceLabelFor(%q) = %q, want %q", dir, got, want)
	}

	// A detached HEAD has no branch: the label falls back to the bare path.
	gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x")
	gitRun(t, dir, "checkout", "-q", "--detach")
	if got, want := workspaceLabelFor(dir), abbreviateHome(dir); got != want {
		t.Errorf("workspaceLabelFor(%q) with detached HEAD = %q, want %q", dir, got, want)
	}
}

// gitRun runs a git command in dir, failing the test if it exits non-zero.
func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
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
