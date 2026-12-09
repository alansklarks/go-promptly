// go-promptly is a Bubble Tea chat TUI that streams tokens from an
// OpenAI-compatible backend (such as a FastAPI service), renders tool
// calls, and keeps the full conversation history.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"go-promptly/internal/chat"
	"go-promptly/internal/llm"
	"go-promptly/internal/tui"
)

func main() {
	apiURL := flag.String("api", "", "OpenAI-compatible base URL, e.g. http://localhost:8000/v1 (empty uses the built-in mock)")
	model := flag.String("model", "gpt-4o-mini", "model name sent to the backend")
	apiKey := flag.String("api-key", os.Getenv("OPENAI_API_KEY"), "bearer token for the backend")
	system := flag.String("system", "", "system prompt")
	delay := flag.Duration("mock-delay", 25*time.Millisecond, "per-token delay for the mock client")
	flag.Parse()

	var client llm.Client
	if *apiURL == "" {
		client = llm.NewMock(*delay)
	} else {
		client = llm.NewOpenAI(*apiURL, *model, *apiKey)
	}

	convo := chat.NewConversation(*system)
	// Seed history with the system prompt so backends that expect it
	// receive it on every request.
	if *system != "" {
		convo.Add(chat.Message{Role: chat.RoleSystem, Blocks: []chat.Block{
			chat.TextBlock{Text: *system},
		}})
	}

	p := tea.NewProgram(tui.New(client, convo), tea.WithAltScreen(), tea.WithMouseAllMotion())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
