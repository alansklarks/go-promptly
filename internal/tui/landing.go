package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// version is the application version number. It is stamped at the bottom-right
// corner of the landing screen (see overlayVersion).
const version = "1.0.0"

// cornerPadding is the horizontal padding between a corner stamp and the
// screen's edge on the landing view: the workspace stamp (bottom-left) starts
// cornerPadding cells past the left edge and the version stamp (bottom-right)
// ends cornerPadding cells short of the right edge, so neither sits flush
// against the screen.
const cornerPadding = 3

// cornerBottomPadding is the vertical padding between the corner stamps and the
// screen's bottom edge on the landing view: both sit on the row
// cornerBottomPadding rows above the view's last row, so they do not sit flush
// against the bottom edge.
const cornerBottomPadding = 1

// workspaceLabel is the landing view's bottom-left corner stamp (see
// overlayWorkspace): the current working directory with the home directory
// abbreviated to ~, plus ":<branch>" when the directory is inside a git
// repository — e.g. "~/dev/myapp:main". It is computed once: the working
// directory cannot change while the app runs.
var workspaceLabel = sync.OnceValue(computeWorkspaceLabel)

// computeWorkspaceLabel returns the workspace label for the current working
// directory; see workspaceLabel.
func computeWorkspaceLabel() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return workspaceLabelFor(dir)
}

// workspaceLabelFor returns the workspace label for dir: the directory with a
// leading home-directory prefix abbreviated to ~, plus ":<branch>" when dir is
// inside a git repository. The branch is empty outside a repository (or when
// git is unavailable), leaving the bare directory.
func workspaceLabelFor(dir string) string {
	label := abbreviateHome(dir)
	if branch := gitBranch(dir); branch != "" {
		label += ":" + branch
	}
	return label
}

// abbreviateHome replaces a leading home-directory prefix of dir with ~:
// "/home/dev/dev/go-promptly" becomes "~/dev/go-promptly", and the home
// directory itself becomes "~". Paths outside the home directory are returned
// unchanged.
func abbreviateHome(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return dir
}

// gitBranch returns the branch checked out at dir, or "" when dir is not
// inside a git repository or git is unavailable. It runs "git branch
// --show-current", which names the branch even before the repository's first
// commit and is empty on a detached HEAD.
func gitBranch(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "branch", "--show-current").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// landingTextareaWidth is the desired width of the composer textarea on the
// landing view. The composer is drawn at this width on terminals wide enough to
// hold it and narrowed to fit on terminals too narrow, so it never overflows the
// screen (see landingComposerBandWidth).
const landingTextareaWidth = 72

// landingComposerPlaceholder is the hint drawn inside the landing view's
// composer while it is empty. It is landing-only: the chat composer carries no
// placeholder (see renderComposer).
const landingComposerPlaceholder = "Ask anything..."

// landingBanner is the app name on the landing view, drawn with the Silkscreen
// pixel font at size 8 — one font pixel per terminal cell, █ for ink:
// "go-" in the user colour and "promptly" in the assistant colour (the split
// column is landingBannerSplit). Silkscreen is not monospaced, so the glyphs
// occupy different-width cells — g(6) o(6) -(5) p(6) r(6) o(6) m(7) p(6) t(5)
// l(5) y(7) — and each glyph's ink sits at its own columns: g(1-4) o(7-10)
// -(13-15) p(18-21) r(24-27) o(30-33) m(36-40) p(43-46) t(49-51) l(54-56)
// y(59-63). Each line is 64 columns wide; trailing spaces keep every line the
// same width.
const landingBanner = `  ███   ██        ███   ███    ██   █   █  ███   ███  █    █   █
 █     █  █       █  █  █  █  █  █  ██ ██  █  █   █   █     █ █ 
 █ ██  █  █  ███  ███   ███   █  █  █ █ █  ███    █   █      █  
 █  █  █  █       █     █ █   █  █  █   █  █      █   █      █  
  ██    ██        █     █  █   ██   █   █  █      █   ███    █  `

// landingBannerSplit is the rune index within each banner line where the colour
// changes from the user colour to the assistant colour. It is the first column
// of the "promptly" half: the advances of "go-" — g(6) + o(6) + -(5) — total
// 17, so the split falls on the blank columns between the hyphen (whose ink
// ends at column 15) and the p (whose ink starts at column 18), keeping the
// colour change between visible glyphs.
const landingBannerSplit = 17

// landingComposerBandWidth is the width of the landing view's composer band: the
// textarea (landingTextareaWidth) plus its left accent column, capped at the
// terminal width so the composer never overflows the screen on narrow terminals.
func (m Model) landingComposerBandWidth() int {
	return min(landingTextareaWidth+composerAccentWidth, m.width)
}

// landingContentHeight is the number of rows available to the landing view's
// centred block: the window height, less the tab strip row when more than one
// tab is open. View keeps the strip visible on the landing page then (see
// View), so the block must leave room for it and the whole view still fills
// the window exactly.
func (m Model) landingContentHeight() int {
	if len(m.sessions) > 1 {
		return max(0, m.height-1)
	}
	return m.height
}

// renderLanding draws the landing view: the two-colour banner, the composer,
// and the key-hint legend, the whole block centred on the screen, with the
// workspace label stamped at the screen's bottom-left corner (see
// overlayWorkspace) and the application version at the bottom-right (see
// overlayVersion). Each tab shows its landing view until its own first prompt is
// submitted; with more than one tab open, View keeps the tab strip visible above
// it.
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

	// Centre the whole block vertically with blank rows above and below, within
	// the rows available beneath the tab strip (see landingContentHeight).
	avail := m.landingContentHeight()
	top := max(0, (avail-len(lines))/2)
	bottom := max(0, avail-len(lines)-top)
	padded := make([]string, 0, len(lines)+top+bottom)
	for range top {
		padded = append(padded, blank)
	}
	padded = append(padded, lines...)
	for range bottom {
		padded = append(padded, blank)
	}
	// The corner stamps go at the screen's bottom corners — the workspace label
	// bottom-left, the version bottom-right — each inset cornerPadding cells
	// from its edge and cornerBottomPadding rows above the bottom edge (see
	// overlayWorkspace, overlayVersion) — after the background is painted, so
	// their insets hold whatever the centred block's height.
	view := paintBackground(strings.Join(padded, "\n"), colorBg)
	view = overlayWorkspace(view, m.width)
	return overlayVersion(view, m.width)
}

// overlayWorkspace stamps the workspace label (the current working directory
// and, inside a git repository, its branch — see workspaceLabel) at the
// bottom-left corner of the view, mirroring overlayVersion at the bottom-right:
// the left end of the row cornerBottomPadding rows above the view's last row,
// inset from the screen's left edge by cornerPadding. Only the cells the stamp
// occupies are replaced (see spliceLine), so the view's height — and every
// row's position — is unchanged. On terminals too narrow to hold the stamp and
// its padding the view is returned untouched.
func overlayWorkspace(view string, width int) string {
	label := workspaceLabel()
	if label == "" {
		return view
	}
	stamp := styleCornerStamp.Render(label)
	w := lipgloss.Width(stamp)
	if width <= w+cornerPadding {
		return view
	}
	lines := strings.Split(view, "\n")
	// The stamp sits cornerBottomPadding rows above the bottom edge; on views
	// too short to spare that many rows it falls on the first row.
	row := max(0, len(lines)-1-cornerBottomPadding)
	lines[row] = spliceLine(lines[row], cornerPadding, w, stamp)
	return strings.Join(lines, "\n")
}

// overlayVersion stamps the application version ("v"+version) at the bottom-right
// corner of the view: the right end of the row cornerBottomPadding rows above
// the view's last row, inset from the screen edge by cornerPadding. Only the
// cells the stamp occupies are replaced (see spliceLine), so the view's height —
// and every row's position — is unchanged. On terminals too narrow to hold the
// stamp and its padding the view is returned untouched.
func overlayVersion(view string, width int) string {
	stamp := styleCornerStamp.Render("v" + version)
	w := lipgloss.Width(stamp)
	if width <= w+cornerPadding {
		return view
	}
	lines := strings.Split(view, "\n")
	// The stamp sits cornerBottomPadding rows above the bottom edge; on views
	// too short to spare that many rows it falls on the first row.
	row := max(0, len(lines)-1-cornerBottomPadding)
	lines[row] = spliceLine(lines[row], width-w-cornerPadding, w, stamp)
	return strings.Join(lines, "\n")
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
// blank columns between the hyphen and the p (landingBannerSplit), so the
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
