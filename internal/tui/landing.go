package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// landingTextareaWidth is the desired width of the composer textarea on the
// landing view. The composer is drawn at this width on terminals wide enough to
// hold it and narrowed to fit on terminals too narrow, so it never overflows the
// screen (see landingComposerBandWidth).
const landingTextareaWidth = 80

// landingBanner is the app name on the landing view, drawn in a block font:
// "go-" in the user colour and "promptly" in the assistant colour (the split
// column is landingBannerSplit). Each line is 55 columns wide; the glyphs sit
// at fixed columns — g(0-3) o(5-8) -(10-13) p(15-18) r(20-23) o(25-28)
// m(30-34) p(36-39) t(41-44) l(46-49) y(51-54) — separated by single blank
// join columns. Trailing spaces keep every line the same width.
const landingBanner = `               █                    █         █        
 ██   ██       ██   ███   ██  █████ ██    █   █    █  █
█  █ █  █      █  █ █    █  █ █ █ █ █  █ ████ █    █  █
█  █ █  █      █  █ █    █  █ █ █ █ █  █  █   █     ██ 
 ██   ██  ████ ██   █     ██  █ █ █ ██     ██ █      █ 
  █            █                    █                █ `

// landingBannerSplit is the rune index within each banner line where the colour
// changes from the user colour to the assistant colour. It is the blank join
// column between the hyphen and the p: g(4) + join(1) + o(4) + join(1) +
// hyphen(4) = 14 columns precede it. Splitting there puts the invisible join
// space on the assistant side, so the colour change falls between visible
// glyphs rather than through one.
const landingBannerSplit = 14

// landingComposerBandWidth is the width of the landing view's composer band: the
// textarea (landingTextareaWidth) plus its left accent column, capped at the
// terminal width so the composer never overflows the screen on narrow terminals.
func (m Model) landingComposerBandWidth() int {
	return min(landingTextareaWidth+composerAccentWidth, m.width)
}

// renderLanding draws the landing view: the two-colour banner, the composer,
// and the key-hint legend, the whole block centred on the screen. It is the
// app's first view, shown until the user submits their first prompt.
//
// The slash menu opens over the banner rather than stacking above it (see
// landingTitleBlock), so the view's height — and every row's position — stays
// fixed whether the menu is open or closed. While the menu is open it sits
// flush against the composer: the separator between the title block (which
// carries the menu) and the composer is painted with the composer band colour
// instead of the app background, so the menu band and the composer band read
// as one surface, as they do in the chat layout (renderBody).
func (m Model) renderLanding() string {
	bandWidth := m.landingComposerBandWidth()

	blocks := make([][]string, 0, 3)
	for _, block := range [][]string{
		m.landingTitleBlock(bandWidth),
		strings.Split(m.renderComposer(bandWidth), "\n"),
		m.renderLegend(),
	} {
		if len(block) > 0 {
			blocks = append(blocks, block)
		}
	}

	// Centre each block as a unit, separated by a blank row. The separator and
	// the vertical centring rows are painted with the app background: an empty
	// or unstyled row shows the terminal's own default background, which need
	// not match the app's, and would read as a broken band around the centred
	// blocks.
	//
	// While the slash menu is open the separator between the title block (which
	// carries the menu) and the composer is painted with the composer band
	// colour instead of the app background, so the menu band and the composer
	// band read as one surface — as they do above the composer in the chat
	// layout. The separator row is kept in both states, so the centred block is
	// always the same height and no row moves when the menu opens or closes.
	blank := lipgloss.NewStyle().Background(colorBg).Render(strings.Repeat(" ", m.width))
	menuSeparator := blank
	if m.slashMenuOpen() {
		menuSeparator = centerBlock([]string{renderBand("", colorInputBg, bandWidth)}, m.width)[0]
	}
	var lines []string
	for i, block := range blocks {
		if i > 0 {
			if i == 1 {
				lines = append(lines, menuSeparator)
			} else {
				lines = append(lines, blank)
			}
		}
		lines = append(lines, centerBlock(block, m.width)...)
	}

	// Centre the whole block vertically with blank rows above and below.
	top := max(0, (m.height-len(lines))/2)
	bottom := max(0, m.height-len(lines)-top)
	padded := make([]string, 0, len(lines)+top+bottom)
	for range top {
		padded = append(padded, blank)
	}
	padded = append(padded, lines...)
	for range bottom {
		padded = append(padded, blank)
	}
	return paintBackground(strings.Join(padded, "\n"), colorBg)
}

// landingTitleBlock is the landing view's title zone: the banner, or — while the
// slash menu is open — the banner with the menu drawn over its bottom rows. The
// menu covers exactly as many banner rows as it has entries and the banner's top
// rows stay visible above it, so the banner never disappears; the zone is always
// exactly as tall as the banner, so the view never shifts when the menu opens or
// closes. The rows it returns are already centred on the screen.
//
// Each row group is centred by its own width: the banner by the width of its
// art, the menu band by the composer's band width. Centring the zone as a single
// block would size it to its widest row — the menu band on wide screens — and
// push the banner off-centre every time the menu opens; centring each group
// separately keeps the banner pinned to the screen's centre line whether the
// menu is open or closed, while the menu band still lines up with the composer
// band beneath it.
func (m Model) landingTitleBlock(bandWidth int) []string {
	banner := renderBannerLines()
	menu := m.renderSlashMenu(bandWidth)
	if menu == "" {
		return centerBlock(banner, m.width)
	}
	menuLines := strings.Split(menu, "\n")
	// The menu is drawn over the banner's bottom rows: the banner's top rows
	// stay visible above it. Each group is centred by its own width before the
	// two are combined (see the doc comment).
	cover := min(len(banner), len(menuLines))
	title := centerBlock(banner, m.width)
	return append(title[:len(title)-cover], centerBlock(menuLines, m.width)...)
}

// renderBannerLines colours the banner in two tones: the "go-" half in the user
// colour and the "promptly" half in the assistant colour. The split falls on the
// blank join column between the hyphen and the p (landingBannerSplit), so the
// colour change lands between visible glyphs.
func renderBannerLines() []string {
	lines := strings.Split(landingBanner, "\n")
	out := make([]string, len(lines))
	for i, line := range lines {
		r := []rune(line)
		out[i] = styleBannerUser.Render(string(r[:landingBannerSplit])) +
			styleBannerAssistant.Render(string(r[landingBannerSplit:]))
	}
	return out
}

// renderLegend draws the key-hint legend beneath the composer, right-aligned to
// the composer band so the hints sit flush with the band's right edge, mirroring
// the chat layout's footer. renderBand paints the app background behind the
// line so it never exposes the terminal default. It returns no lines when the
// terminal is too narrow for any hint.
func (m Model) renderLegend() []string {
	hint := m.renderHelp(m.landingComposerBandWidth())
	if hint == "" {
		return nil
	}
	pad := max(0, m.landingComposerBandWidth()-lipgloss.Width(hint))
	return strings.Split(renderBand(strings.Repeat(" ", pad)+hint, colorBg, m.landingComposerBandWidth()), "\n")
}

// centerBlock centres a block of lines horizontally within width, keeping the
// block's internal alignment: every line is first padded to the block's widest
// line, so ragged art stays aligned, then the uniform block is centred. Lines
// wider than width overflow it and are clipped by the terminal.
//
// The centring padding is painted with the app background: unstyled spaces
// would otherwise inherit whatever SGR state the preceding line left active,
// which makes the regions flanking a centred block render in inconsistent
// colours (the band colour bleeding into some rows' margins, the app background
// into others).
func centerBlock(lines []string, width int) []string {
	blockWidth := 0
	for _, line := range lines {
		if w := lipgloss.Width(line); w > blockWidth {
			blockWidth = w
		}
	}
	left := max(0, (width-blockWidth)/2)
	right := max(0, width-left-blockWidth)
	pad := lipgloss.NewStyle().Background(colorBg)
	lead := pad.Render(strings.Repeat(" ", left))
	trail := pad.Render(strings.Repeat(" ", right))

	out := make([]string, len(lines))
	for i, line := range lines {
		if w := lipgloss.Width(line); w < blockWidth {
			line += pad.Render(strings.Repeat(" ", blockWidth-w))
		}
		out[i] = lead + line + trail
	}
	return out
}
