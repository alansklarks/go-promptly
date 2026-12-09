// Package llm provides streaming chat clients used by the TUI.
//
// The Client interface abstracts the backend so the UI can run against
// either a real OpenAI-compatible endpoint (the future FastAPI service)
// or the built-in mock client for development.
package llm

import (
	"context"

	"go-promptly/internal/chat"
)

// EventType classifies events on a stream.
type EventType int

// Event types emitted by Client.Stream.
const (
	// EventToken carries one streamed text fragment.
	EventToken EventType = iota
	// EventToolCall carries a fully accumulated tool call. Tool-call
	// argument deltas are reassembled by the client before emitting.
	EventToolCall
	// EventDone signals the response completed successfully. It is the
	// final event on a successful stream.
	EventDone
	// EventError signals failure. It is always the final event.
	EventError
)

// Event is one item on a stream. Which fields are meaningful depends on
// Type:
//
//	EventToken    -> Token
//	EventToolCall -> Call
//	EventError    -> Err
type Event struct {
	Type  EventType
	Token string
	Call  chat.ToolCallBlock
	Err   error
}

// Client streams chat completions for a conversation.
//
// Implementations must close the returned channel once the stream ends
// (successfully, with an error, or because the context was canceled).
type Client interface {
	// Stream sends the conversation history and returns a channel of
	// events. The context controls cancellation of the underlying
	// request.
	Stream(ctx context.Context, msgs []chat.Message) <-chan Event

	// Name returns a short human-readable description of the backend,
	// shown in the status bar.
	Name() string
}
