package tui

import (
	"github.com/charmbracelet/lipgloss"
)

// Agent is one named assistant configuration that shift+tab cycles through.
// Each agent carries the accent colour its turns are marked with: the
// composer's left accent, user messages in the transcript, the slash menu's
// selection sliver and the palette's selected row all take the active agent's
// colour, so switching agents repaints every accent surface at once.
type Agent struct {
	Name   string
	Accent lipgloss.TerminalColor
}

// agents is the list shift+tab cycles through, in order; the first entry is
// the app's default. Edit, add or reorder entries here to change the cycle —
// the accent colour is what identifies the active agent on screen.
var agents = []Agent{
	{Name: "default", Accent: colorUser},
	{Name: "coder", Accent: colorOK},
	{Name: "creative", Accent: colorTool},
}

// currentAgent returns the agent shift+tab last selected. The index is taken
// modulo the list length, so a stale index can never panic.
func (m Model) currentAgent() Agent {
	if len(agents) == 0 {
		return Agent{}
	}
	return agents[m.agent%len(agents)]
}

// cycleAgent advances to the next agent, wrapping around at the end of the
// list. The active session's transcript is re-rendered so the user turns'
// accent follows the new agent (the other accent surfaces are rendered fresh
// on every view).
func (m *Model) cycleAgent() {
	if len(agents) == 0 {
		return
	}
	m.agent = (m.agent + 1) % len(agents)
	m.refreshTranscript()
}
