package llm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go-promptly/internal/chat"
)

// MockClient streams a canned response so the UI can be developed and
// demoed without a backend. It echoes the user's last message, pauses to
// "call a tool", then continues.
type MockClient struct {
	// TokenDelay is the pause between streamed tokens. Zero means no delay.
	TokenDelay time.Duration
}

// NewMock returns a MockClient with the given per-token delay.
func NewMock(tokenDelay time.Duration) *MockClient {
	return &MockClient{TokenDelay: tokenDelay}
}

// Name implements Client.
func (MockClient) Name() string { return "mock" }

// Stream implements Client.
func (m MockClient) Stream(ctx context.Context, msgs []chat.Message) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		if err := m.stream(ctx, msgs, out); err != nil {
			out <- Event{Type: EventError, Err: err}
		}
	}()
	return out
}

func (m MockClient) stream(ctx context.Context, msgs []chat.Message, out chan<- Event) error {
	question := ""
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == chat.RoleUser {
			question = msgs[i].Text()
			break
		}
	}

	reply := fmt.Sprintf(
		"You said: %q.\n\nLet me check the weather for you first.",
		question,
	)
	for _, word := range strings.Split(reply, " ") {
		if err := sleep(ctx, m.TokenDelay); err != nil {
			return err
		}
		out <- Event{Type: EventToken, Token: word + " "}
	}

	if err := sleep(ctx, 300*time.Millisecond); err != nil {
		return err
	}
	out <- Event{Type: EventToolCall, Call: chat.ToolCallBlock{
		ID:    "call_mock_1",
		Name:  "get_weather",
		Input: `{"city": "Berlin"}`,
	}}

	if err := sleep(ctx, 200*time.Millisecond); err != nil {
		return err
	}
	continuation := "And the forecast says: 21°C and sunny. Anything else I can help with?"
	for _, word := range strings.Split(continuation, " ") {
		if err := sleep(ctx, m.TokenDelay); err != nil {
			return err
		}
		out <- Event{Type: EventToken, Token: word + " "}
	}

	out <- Event{Type: EventDone}
	return nil
}

// sleep waits for d or until ctx is done, reporting ctx.Err() on cancel.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
