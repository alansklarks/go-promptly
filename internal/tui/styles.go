package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/lipgloss"
)

// Palette and reusable styles for the chat UI.
var (
	colorBg              = lipgloss.Color("#000000") // pure black app background
	colorUser            = lipgloss.Color("39")      // blue
	colorAssistant       = lipgloss.Color("170")     // purple
	colorTool            = lipgloss.Color("214")     // orange
	colorError           = lipgloss.Color("196")     // red
	colorMuted           = lipgloss.Color("240")
	colorOK              = lipgloss.Color("42")      // green
	colorInputBg         = lipgloss.Color("235")     // composer band, slightly lighter than the app background
	colorPaletteSelectBg = lipgloss.Color("#0087d7") // palette selection band, a darker shade of the cursor blue (39)
	colorHelpKey         = lipgloss.Color("15")      // white
	colorHelpDesc        = lipgloss.Color("250")     // slightly darker than the help key

	styleAssistantLabel = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorAssistant)

	styleToolLabel = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorTool)

	styleToolBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorTool).
			Padding(0, 1)

	styleError = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorError)

	styleMuted = lipgloss.NewStyle().
			Foreground(colorMuted)

	// styleCornerStamp is the style of the landing screen's muted stamps: the
	// workspace label at the left end of the legend line (see renderLegend)
	// and the application version at the bottom-right corner (see
	// overlayVersion). It carries the app background alongside the muted
	// foreground so the stamps' cells match the screen instead of showing the
	// terminal's default background (the stamps' own resets would otherwise
	// clear whatever background was active).
	styleCornerStamp = lipgloss.NewStyle().
				Foreground(colorMuted).
				Background(colorBg)

	// styleTabActive is the selected tab at the top of the layout. Its
	// background matches the composer band so the active chat reads as the
	// surface currently in use. Tabs are flush against the terminal edge; the
	// body below them is framed.
	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(colorInputBg).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Background(colorBg).
				Padding(0, 1)

	// styleTabAdd is the "+" affordance to the right of the tabs.
	styleTabAdd = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorMuted).
			Background(colorBg).
			Padding(0, 1)

	// styleBannerUser and styleBannerAssistant colour the two halves of the
	// landing banner: "go-" in the user colour and "promptly" in the assistant
	// colour. The split column is landingBannerSplit.
	styleBannerUser = lipgloss.NewStyle().
			Foreground(colorUser)

	styleBannerAssistant = lipgloss.NewStyle().
				Foreground(colorAssistant)

	// styleBody insets the area below the tab strip so its contents do not
	// touch the terminal edges. It has no visible frame; it just paints the
	// black app background across the full width. The top inset is zero so the
	// body stays flush against the tab strip; left, right and bottom get
	// padding.
	styleBody = lipgloss.NewStyle().
			Background(colorBg).
			Padding(0, 2, 0, 2)

	// styleComposerBand paints the input area itself with the composer colour.
	// User messages in the transcript reuse it so both read as the same box.
	styleComposerBand = lipgloss.NewStyle().
				Background(colorInputBg)

	styleHelpKey = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorHelpKey)

	styleHelpDesc = lipgloss.NewStyle().
			Foreground(colorHelpDesc)

	// Command palette styles. The selected row is highlighted with a blue band
	// a shade darker than the search cursor, distinct from the composer's
	// neutral grey band. stylePalettePlaceholder is the hint text shown in the
	// search line while the filter is empty.
	stylePalettePlaceholder = lipgloss.NewStyle().
				Foreground(colorMuted)

	stylePaletteInput = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("230"))

	stylePaletteCursor = lipgloss.NewStyle().
				Foreground(colorUser)

	// stylePaletteSelectedName is the highlighted row's name, brightened
	// against the selection band. The row's left sliver uses accentStyle with
	// the selection band as its background (see renderPaletteRow).
	stylePaletteSelectedName = lipgloss.NewStyle().
					Bold(true).
					Foreground(lipgloss.Color("230")).
					Background(colorPaletteSelectBg)

	stylePaletteSelectedDesc = lipgloss.NewStyle().
					Foreground(colorHelpDesc).
					Background(colorPaletteSelectBg)

	// stylePaletteSelectedBand extends the selection highlight across the full
	// row width, matching the selected name and description backgrounds.
	stylePaletteSelectedBand = lipgloss.NewStyle().
					Background(colorPaletteSelectBg)

	stylePaletteName = lipgloss.NewStyle().
				Foreground(colorHelpDesc)

	stylePaletteDesc = lipgloss.NewStyle().
				Foreground(colorMuted)

	// Slash-command menu styles. The menu shares the composer's band and
	// accent; the selected entry is brightened while the rest stay muted.
	styleSlashName = lipgloss.NewStyle().
			Foreground(colorHelpDesc)

	styleSlashDesc = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleSlashSelectedName = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("230"))

	styleSlashSelectedDesc = lipgloss.NewStyle().
				Foreground(colorHelpDesc)
)

// accentStyle returns the style for an accent glyph tinted with an agent's
// accent colour over the given band background. The composer's left accent,
// user messages in the transcript, the slash menu's selection sliver and the
// palette's selected row all take the active agent's colour (see agents.go),
// so the accent repaints everywhere it appears when shift+tab switches agent.
// The cell shares the band background so the glyph sits flush against the
// band; only the glyph itself is coloured.
func accentStyle(accent lipgloss.TerminalColor, bg lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(accent).
		Background(bg)
}

// composerStyles returns the textarea's focused/blurred style sets adapted to
// the composer band. The background has to be painted by the textarea itself:
// renderInput's outer band only fills the cells the textarea does not cover,
// and the textarea emits its own ANSI resets per span, which wipe that outer
// background and leave the terminal's default colour in the middle while only
// the edges stay dark. Setting Base makes every cell the textarea writes share
// the band colour. CursorLine and EndOfBuffer are cleared so their defaults
// (a black cursor-line band and black end-of-buffer foreground) do not override
// the inherited background. The composer is then delineated by its accent
// flush against the input band's background.
func composerStyles() (focused, blurred textarea.Style) {
	focused, blurred = textarea.DefaultStyles()
	for _, s := range []*textarea.Style{&focused, &blurred} {
		// The padding gives the text breathing room inside the band while the
		// accent remains flush against the band's left edge. The vertical
		// padding keeps the first and last text lines clear of the band's top
		// and bottom edges.
		s.Base = s.Base.Background(colorInputBg).
			Padding(composerVerticalPadding, composerPadding)
		s.CursorLine = lipgloss.NewStyle()
		s.EndOfBuffer = lipgloss.NewStyle()
	}
	return focused, blurred
}

// backgroundSeq returns the SGR sequence that sets c as the background for the
// active colour profile, or "" when colour is unavailable.
func backgroundSeq(c lipgloss.TerminalColor) string {
	const reset = "\x1b[0m"
	probe := lipgloss.NewStyle().Background(c).Render(" ")
	if !strings.HasSuffix(probe, reset) {
		return ""
	}
	return strings.TrimSuffix(probe, " "+reset)
}

// paintBackground re-asserts c as the background after every ANSI reset in s.
// Child views (the textarea, its viewport, the transcript) emit their own
// resets mid-line, and the viewport pads short lines with unstyled spaces; a
// background set only at the start of a line is wiped by those resets, so the
// terminal's default colour shows through as gaps. Re-applying the background
// after each reset keeps it solid from edge to edge. The returned string ends
// with a reset so the background does not bleed past s.
func paintBackground(s string, c lipgloss.TerminalColor) string {
	const reset = "\x1b[0m"
	bg := backgroundSeq(c)
	if bg == "" {
		return s
	}
	return bg + strings.ReplaceAll(s, reset, reset+bg) + reset
}
