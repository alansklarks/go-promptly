package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-promptly/internal/chat"
)

func TestReadSSE(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"Hello"}}]}`,
		``,
		`data: {"choices":[{"delta":{"content":" world"}}]}`,
		// Tool call fragments split across chunks, two calls interleaved.
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"get_weather","arguments":""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"ci"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ty\":\"Berlin\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","function":{"name":"search","arguments":"{}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c := NewOpenAI("", "test", "")
	events := collect(t, func(ch chan<- Event) error {
		return c.readSSE(strings.NewReader(stream), ch)
	})

	var tokens []string
	var calls []chat.ToolCallBlock
	for _, ev := range events {
		switch ev.Type {
		case EventToken:
			tokens = append(tokens, ev.Token)
		case EventToolCall:
			calls = append(calls, ev.Call)
		case EventError:
			t.Fatalf("unexpected error event: %v", ev.Err)
		}
	}

	if got := strings.Join(tokens, ""); got != "Hello world" {
		t.Errorf("tokens = %q, want %q", got, "Hello world")
	}
	if len(calls) != 2 {
		t.Fatalf("got %d tool calls, want 2", len(calls))
	}
	if calls[0].Name != "get_weather" || calls[0].ID != "call_a" ||
		calls[0].Input != `{"city":"Berlin"}` {
		t.Errorf("call 0 = %+v", calls[0])
	}
	if calls[1].Name != "search" || calls[1].Input != "{}" {
		t.Errorf("call 1 = %+v", calls[1])
	}
}

func TestMockClientStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	m := NewMock(0)
	var tokens, calls, dones int
	var lastErr error
	for ev := range m.Stream(ctx, []chat.Message{{
		Role:   chat.RoleUser,
		Blocks: []chat.Block{chat.TextBlock{Text: "hi"}},
	}}) {
		switch ev.Type {
		case EventToken:
			tokens++
		case EventToolCall:
			calls++
		case EventDone:
			dones++
		case EventError:
			lastErr = ev.Err
		}
	}
	if lastErr != nil {
		t.Fatalf("stream error: %v", lastErr)
	}
	if tokens == 0 || calls != 1 || dones != 1 {
		t.Errorf("tokens=%d calls=%d dones=%d", tokens, calls, dones)
	}
}

func TestOpenAIClientEndToEnd(t *testing.T) {
	// Fake OpenAI-compatible backend serving an SSE stream.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(req.Messages) != 2 || req.Messages[0].Role != "system" ||
			req.Messages[1].Role != "user" || req.Messages[1].Content != "hi" {
			t.Errorf("unexpected request messages: %+v", req.Messages)
		}
		if !req.Stream {
			t.Error("stream not requested")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi \"}}]}\n\n"+
			"data: {\"choices\":[{\"delta\":{\"content\":\"there\"},\"finish_reason\":\"stop\"}]}\n\n"+
			"data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	client := NewOpenAI(srv.URL+"/v1", "test-model", "secret")
	events := collect(t, func(ch chan<- Event) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for ev := range client.Stream(ctx, []chat.Message{
			{Role: chat.RoleSystem, Blocks: []chat.Block{chat.TextBlock{Text: "sys"}}},
			{Role: chat.RoleUser, Blocks: []chat.Block{chat.TextBlock{Text: "hi"}}},
		}) {
			ch <- ev
		}
		return nil
	})

	var text string
	var dones int
	for _, ev := range events {
		switch ev.Type {
		case EventToken:
			text += ev.Token
		case EventDone:
			dones++
		case EventError:
			t.Fatalf("error event: %v", ev.Err)
		}
	}
	if text != "hi there" || dones != 1 {
		t.Errorf("text=%q dones=%d", text, dones)
	}
}

// collect runs fn with a channel and returns every event it emits.
func collect(t *testing.T, fn func(ch chan<- Event) error) []Event {
	t.Helper()
	ch := make(chan Event, 256)
	var collected []Event
	done := make(chan struct{})
	go func() {
		for ev := range ch {
			collected = append(collected, ev)
		}
		close(done)
	}()
	err := fn(ch)
	close(ch)
	<-done
	if err != nil {
		t.Fatalf("fn failed: %v", err)
	}
	return collected
}
