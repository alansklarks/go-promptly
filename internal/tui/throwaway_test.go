package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestThrowawayWrap(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		plain := func(s string) string { return ansiEscape.ReplaceAllString(s, "") }
		widths := func(s string) []int {
			var out []int
			for _, l := range strings.Split(plain(s), "\n") {
				out = append(out, len([]rune(l)))
			}
			return out
		}
		t.Logf("case1 Width(10) Pad(0,2) 10chars: %v", widths(lipgloss.NewStyle().Width(10).Padding(0, 2).Render("0123456789")))
		t.Logf("case2 Width(52) Pad(1,2) 52dash: %v", widths(lipgloss.NewStyle().Width(52).Padding(1, 2).Render(strings.Repeat("-", 52))))
		t.Logf("case3 Width(56) Pad(1,2) 52dash: %v", widths(lipgloss.NewStyle().Width(56).Padding(1, 2).Render(strings.Repeat("-", 52))))
		t.Logf("case4 Width(52) Pad(0,1) Border 52chars: %v", widths(lipgloss.NewStyle().Width(52).Padding(0, 1).Border(lipgloss.RoundedBorder()).Render("0123456789")))
	})
}
