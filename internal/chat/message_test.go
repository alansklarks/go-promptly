package chat

import (
	"strings"
	"testing"
)

func TestAppendTextMerges(t *testing.T) {
	var m Message
	m.AppendText("Hello")
	m.AppendText(", ")
	m.AppendText("world")

	if len(m.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1 (streamed tokens should merge)", len(m.Blocks))
	}
	if got := m.Text(); got != "Hello, world" {
		t.Errorf("Text() = %q", got)
	}
}

func TestAppendTextAfterToolCallStartsNewBlock(t *testing.T) {
	var m Message
	m.Blocks = append(m.Blocks, TextBlock{Text: "before"})
	m.Blocks = append(m.Blocks, ToolCallBlock{Name: "f"})
	m.AppendText("after")

	if len(m.Blocks) != 3 {
		t.Fatalf("blocks = %d, want 3", len(m.Blocks))
	}
	if _, ok := m.Blocks[2].(TextBlock); !ok {
		t.Errorf("last block = %T, want TextBlock", m.Blocks[2])
	}
}

func TestConversationStreamingHelpers(t *testing.T) {
	c := NewConversation("sys")
	c.Add(Message{Role: RoleUser, Blocks: []Block{TextBlock{Text: "hi"}}})

	c.AppendAssistantText("Hel")
	c.AppendAssistantText("lo")
	c.AppendAssistantBlock(ToolCallBlock{Name: "f", Input: "{}"})
	c.AppendAssistantText(" done")

	msgs := c.Messages()
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	last := msgs[1]
	if last.Role != RoleAssistant {
		t.Errorf("role = %v", last.Role)
	}
	if len(last.Blocks) != 3 {
		t.Fatalf("blocks = %d, want 3 (text, tool call, text)", len(last.Blocks))
	}
	if got := last.Text(); got != "Hello done" {
		t.Errorf("Text() = %q", got)
	}

	// Trimming an empty trailing assistant message (failed stream).
	c.Add(Message{Role: RoleAssistant})
	if !c.TrimTrailingEmptyAssistant() {
		t.Error("TrimTrailingEmptyAssistant = false, want true")
	}
	if c.Len() != 2 {
		t.Errorf("len after trim = %d, want 2", c.Len())
	}
	if c.TrimTrailingEmptyAssistant() {
		t.Error("trim should be a no-op on a user message")
	}
}

func TestConversationClearKeepsSystem(t *testing.T) {
	c := NewConversation("sys prompt")
	c.Add(Message{Role: RoleUser, Blocks: []Block{TextBlock{Text: strings.Repeat("x", 10)}}})
	c.Clear()
	if c.Len() != 0 {
		t.Errorf("len = %d after Clear", c.Len())
	}
	if c.SystemPrompt() != "sys prompt" {
		t.Error("system prompt lost on Clear")
	}
}
