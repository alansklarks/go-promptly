package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"go-promptly/internal/chat"
)

// TestShiftTabCyclesAgents verifies shift+tab advances through the agent list
// and wraps around, from the landing composer, the chat composer and the
// transcript focus alike: the key is handled before focus routing, so every
// text surface cycles the agent.
func TestShiftTabCyclesAgents(t *testing.T) {
	if len(agents) < 2 {
		t.Fatalf("agents list has %d entries, want at least 2 to cycle", len(agents))
	}
	cycle := func(m Model) Model {
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyShiftTab})
		return m
	}
	for _, tc := range []struct {
		name    string
		model   Model
		focus   bool
		landing bool
	}{
		{"landing composer", newTestModel(), true, true},
		{"chat composer", newTestModelInChat(), true, false},
		{"transcript focus", newTestModelInChat(), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.model
			m.focusInput = tc.focus
			for i := 1; i <= len(agents); i++ {
				m = cycle(m)
				if got, want := m.agent, i%len(agents); got != want {
					t.Fatalf("after %d shift+tab presses agent = %d, want %d", i, got, want)
				}
			}
		})
	}
}

// TestAgentAccentRepaintsComposer verifies the composer's left accent carries
// the active agent's colour, and repaints with the new agent after a
// shift+tab cycle.
func TestAgentAccentRepaintsComposer(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		accentSeq := func(a Agent) string {
			return lipgloss.NewStyle().Foreground(a.Accent).Background(colorInputBg).Render("▌")
		}
		m := newTestModelInChat()
		out := m.renderInput()
		if !strings.Contains(out, accentSeq(agents[0])) {
			t.Errorf("composer does not paint the first agent's accent:\n%q", out)
		}
		if strings.Contains(out, accentSeq(agents[1])) {
			t.Errorf("composer already paints the second agent's accent:\n%q", out)
		}

		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyShiftTab})
		out = m.renderInput()
		if !strings.Contains(out, accentSeq(agents[1])) {
			t.Errorf("composer does not repaint with the new agent's accent:\n%q", out)
		}
		if strings.Contains(out, accentSeq(agents[0])) {
			t.Errorf("composer still paints the old agent's accent:\n%q", out)
		}
	})
}

// TestUserMessagesTakeAgentAccent verifies the transcript path: user turns are
// rendered with the active agent's accent, and re-render with the new agent
// after a shift+tab cycle.
func TestUserMessagesTakeAgentAccent(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		accentSeq := func(a Agent) string {
			return lipgloss.NewStyle().Foreground(a.Accent).Background(colorInputBg).Render("▌")
		}
		m := newTestModelInChat()
		m.activeSession().convo.Add(chat.Message{Role: chat.RoleUser, Blocks: []chat.Block{
			chat.TextBlock{Text: "hello"},
		}})
		m.refreshTranscript()

		out := m.View()
		if !strings.Contains(out, accentSeq(agents[0])) {
			t.Errorf("user turn does not paint the first agent's accent:\n%q", out)
		}

		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyShiftTab})
		out = m.View()
		if !strings.Contains(out, accentSeq(agents[1])) {
			t.Errorf("user turn does not repaint with the new agent's accent:\n%q", out)
		}
		if strings.Contains(out, accentSeq(agents[0])) {
			t.Errorf("view still paints the old agent's accent:\n%q", out)
		}
	})
}

// TestLegendShowsAgentHint verifies the key-hint legend lists the shift+tab
// hint to the left of the ctrl+p commands hint, in both the chat footer and
// the landing legend (they share renderHelp).
func TestLegendShowsAgentHint(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		for name, hint := range map[string]string{
			"chat footer":  newTestModelInChat().renderHelp(200),
			"landing hint": newTestModel().renderHelp(200),
		} {
			plain := ansiEscape.ReplaceAllString(hint, "")
			tab := strings.Index(plain, "shift+tab")
			p := strings.Index(plain, "ctrl+p")
			if tab < 0 || p < 0 {
				t.Errorf("%s: legend missing a hint: %q", name, plain)
				continue
			}
			if tab > p {
				t.Errorf("%s: shift+tab hint should sit left of ctrl+p: %q", name, plain)
			}
			if !strings.Contains(plain, "agents") {
				t.Errorf("%s: legend missing the agents description: %q", name, plain)
			}
		}
	})
}

// TestShiftTabIgnoredWhilePaletteOpen verifies the command palette stays modal:
// while it is open, shift+tab does not cycle the agent — every key belongs to
// the dialog, as with the other keys.
func TestShiftTabIgnoredWhilePaletteOpen(t *testing.T) {
	m := newTestModel()
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.palette.open {
		t.Fatal("palette did not open")
	}
	m, _ = upd(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.agent != 0 {
		t.Errorf("agent changed while the palette is open: %d", m.agent)
	}
	if m.palette.filter != "" {
		t.Errorf("palette filter changed: %q", m.palette.filter)
	}
}

// TestPaletteSelectionAccentFollowsAgent verifies the palette's selected-row
// sliver carries the active agent's accent.
func TestPaletteSelectionAccentFollowsAgent(t *testing.T) {
	withColorProfile(t, termenv.ANSI256, func() {
		accentSeq := func(a Agent) string {
			return lipgloss.NewStyle().Foreground(a.Accent).Background(colorPaletteSelectBg).Render("▌")
		}
		m := newTestModel()
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
		if out := m.renderPaletteDialog(); !strings.Contains(out, accentSeq(agents[0])) {
			t.Errorf("palette selection does not paint the first agent's accent:\n%q", out)
		}

		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyEsc})
		if m.palette.open {
			t.Fatal("palette did not close on esc")
		}
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyShiftTab})
		m, _ = upd(m, tea.KeyMsg{Type: tea.KeyCtrlP})
		if out := m.renderPaletteDialog(); !strings.Contains(out, accentSeq(agents[1])) {
			t.Errorf("palette selection does not repaint with the new agent's accent:\n%q", out)
		}
	})
}
