package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"go-promptly/internal/chat"
)

// OpenAIClient streams chat completions from an OpenAI-compatible
// /chat/completions endpoint (e.g. the future FastAPI backend) using
// server-sent events.
type OpenAIClient struct {
	baseURL string // e.g. http://localhost:8000/v1
	model   string
	apiKey  string

	http *http.Client
}

// NewOpenAI returns a client for an OpenAI-compatible API. baseURL is
// the API root (without the /chat/completions suffix), model is the
// model name to request, and apiKey may be empty for local servers.
func NewOpenAI(baseURL, model, apiKey string) *OpenAIClient {
	return &OpenAIClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		apiKey:  apiKey,
		http:    &http.Client{Timeout: 5 * time.Minute},
	}
}

// Name implements Client.
func (c *OpenAIClient) Name() string {
	if c.model != "" {
		return "openai:" + c.model
	}
	return "openai"
}

// chatRequest is the OpenAI chat completions request body.
type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []wireMessage `json:"messages"`
	Stream      bool          `json:"stream"`
	Temperature *float64      `json:"temperature,omitempty"`
}

// wireMessage is the OpenAI wire format for a message. Tool results are
// sent as role=tool messages carrying the call id.
type wireMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// Stream implements Client.
func (c *OpenAIClient) Stream(ctx context.Context, msgs []chat.Message) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		if err := c.stream(ctx, msgs, out); err != nil {
			out <- Event{Type: EventError, Err: err}
			return
		}
		out <- Event{Type: EventDone}
	}()
	return out
}

func (c *OpenAIClient) stream(ctx context.Context, msgs []chat.Message, out chan<- Event) error {
	body, err := json.Marshal(c.buildRequest(msgs))
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", c.baseURL, err)
	}
	defer func() { _, _ = io.Copy(io.Discard, resp.Body); resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("backend returned %s: %s", resp.Status, strings.TrimSpace(string(snippet)))
	}

	return c.readSSE(resp.Body, out)
}

func (c *OpenAIClient) buildRequest(msgs []chat.Message) chatRequest {
	wire := make([]wireMessage, 0, len(msgs))
	for _, m := range msgs {
		wm := wireMessage{Role: string(m.Role)}
		switch m.Role {
		case chat.RoleTool:
			for _, b := range m.Blocks {
				if tr, ok := b.(chat.ToolResultBlock); ok {
					wm.ToolCallID = tr.CallID
					wm.Content = tr.Output
				}
			}
		default:
			wm.Content = m.Text()
		}
		wire = append(wire, wm)
	}
	return chatRequest{Model: c.model, Messages: wire, Stream: true}
}

// sseChunk is one decoded streaming chunk.
type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// readSSE parses an OpenAI-style event stream from r.
func (c *OpenAIClient) readSSE(r io.Reader, out chan<- Event) error {
	br := bufio.NewReaderSize(r, 1<<20) // tool-call arguments can be large

	// Accumulate streamed tool-call fragments by index; OpenAI sends the
	// id and name in the first fragment and arguments in pieces.
	type accCall struct {
		id   string
		name string
		args strings.Builder
	}
	tools := map[int]*accCall{}

	// flushTools emits accumulated tool calls in index order.
	flushTools := func() error {
		if len(tools) == 0 {
			return nil
		}
		idxs := make([]int, 0, len(tools))
		for i := range tools {
			idxs = append(idxs, i)
		}
		sort.Ints(idxs)
		for _, i := range idxs {
			a := tools[i]
			out <- Event{Type: EventToolCall, Call: chat.ToolCallBlock{
				ID:    a.id,
				Name:  a.name,
				Input: a.args.String(),
			}}
		}
		tools = map[int]*accCall{}
		return nil
	}

	for {
		line, err := br.ReadString('\n')
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if data == "[DONE]" {
				return flushTools()
			}
			if data != "" {
				var chunk sseChunk
				if err := json.Unmarshal([]byte(data), &chunk); err != nil {
					return fmt.Errorf("decode chunk: %w", err)
				}
				for _, ch := range chunk.Choices {
					if ch.Delta.Content != "" {
						out <- Event{Type: EventToken, Token: ch.Delta.Content}
					}
					for _, tc := range ch.Delta.ToolCalls {
						a := tools[tc.Index]
						if a == nil {
							a = &accCall{}
							tools[tc.Index] = a
						}
						if tc.ID != "" {
							a.id = tc.ID
						}
						if tc.Function.Name != "" {
							a.name = tc.Function.Name
						}
						a.args.WriteString(tc.Function.Arguments)
					}
					// A finish reason means the model stopped generating;
					// any tool calls it requested are now complete.
					if ch.FinishReason != nil && len(tools) > 0 {
						if err := flushTools(); err != nil {
							return err
						}
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return flushTools()
			}
			return fmt.Errorf("read stream: %w", err)
		}
	}
}
