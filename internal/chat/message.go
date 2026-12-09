// Package chat defines the conversation domain model shared by the
// transport layer (internal/llm) and the UI layer (internal/tui).
//
// Roles follow the OpenAI chat format so history can be forwarded to an
// OpenAI-compatible API (e.g. the future FastAPI backend) as-is.
package chat

import (
	"strings"
	"time"
)

// Role identifies the author of a message.
type Role string

// Message roles, matching the OpenAI chat completion API.
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Block is one piece of content inside a message. A message is an ordered
// list of blocks, which lets tool calls interleave with text in the order
// the model emitted them.
type Block interface {
	block()
}

// TextBlock is plain user or model text.
type TextBlock struct {
	Text string
}

func (TextBlock) block() {}

// ToolCallBlock records a tool invocation requested by the model.
// ID is the provider-assigned call id that must be echoed back when the
// result is sent as a RoleTool message.
type ToolCallBlock struct {
	ID    string
	Name  string
	Input string // raw JSON arguments as emitted by the model
}

func (ToolCallBlock) block() {}

// ToolResultBlock is the outcome of a ToolCallBlock, sent back to the
// model as a RoleTool message.
type ToolResultBlock struct {
	CallID  string
	Name    string
	Output  string
	IsError bool
}

func (ToolResultBlock) block() {}

// Message is a single turn in the conversation.
type Message struct {
	Role    Role
	Blocks  []Block
	Created time.Time
}

// Text returns the concatenation of all text blocks in the message.
func (m Message) Text() string {
	var sb strings.Builder
	for _, b := range m.Blocks {
		if tb, ok := b.(TextBlock); ok {
			sb.WriteString(tb.Text)
		}
	}
	return sb.String()
}

// AppendText appends s to the message, merging into the trailing text
// block when possible so streamed tokens stay contiguous.
func (m *Message) AppendText(s string) {
	if n := len(m.Blocks); n > 0 {
		if tb, ok := m.Blocks[n-1].(TextBlock); ok {
			m.Blocks[n-1] = TextBlock{Text: tb.Text + s}
			return
		}
	}
	m.Blocks = append(m.Blocks, TextBlock{Text: s})
}

// Conversation holds the full message history for a chat session.
type Conversation struct {
	system string
	msgs   []Message
}

// NewConversation returns an empty conversation with the given system
// prompt (may be empty).
func NewConversation(system string) *Conversation {
	return &Conversation{system: system}
}

// SystemPrompt returns the configured system prompt.
func (c *Conversation) SystemPrompt() string { return c.system }

// Messages returns a copy of the history, safe for callers to keep.
func (c *Conversation) Messages() []Message {
	out := make([]Message, len(c.msgs))
	copy(out, c.msgs)
	return out
}

// Add appends a message to the history.
func (c *Conversation) Add(m Message) {
	if m.Created.IsZero() {
		m.Created = time.Now()
	}
	c.msgs = append(c.msgs, m)
}

// AppendAssistantText appends s to the trailing assistant message, creating
// one if necessary. It is the streaming write path: tokens arrive one at a
// time and are merged into the final text block.
func (c *Conversation) AppendAssistantText(s string) {
	c.ensureAssistant()
	c.msgs[len(c.msgs)-1].AppendText(s)
}

// AppendAssistantBlock appends b to the trailing assistant message,
// creating one if necessary.
func (c *Conversation) AppendAssistantBlock(b Block) {
	c.ensureAssistant()
	c.msgs[len(c.msgs)-1].Blocks = append(c.msgs[len(c.msgs)-1].Blocks, b)
}

// TrimTrailingEmptyAssistant removes a trailing assistant message that has
// no content, e.g. after a failed stream. It reports whether it trimmed.
func (c *Conversation) TrimTrailingEmptyAssistant() bool {
	if n := len(c.msgs); n > 0 && c.msgs[n-1].Role == RoleAssistant && len(c.msgs[n-1].Blocks) == 0 {
		c.msgs = c.msgs[:n-1]
		return true
	}
	return false
}

func (c *Conversation) ensureAssistant() {
	if n := len(c.msgs); n == 0 || c.msgs[n-1].Role != RoleAssistant {
		c.Add(Message{Role: RoleAssistant})
	}
}

// Clear drops all messages, keeping the system prompt.
func (c *Conversation) Clear() { c.msgs = nil }

// Len returns the number of messages in the history.
func (c *Conversation) Len() int { return len(c.msgs) }
