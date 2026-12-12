# go-promptly

A Bubble Tea terminal chat client that streams tokens from an
OpenAI-compatible backend, renders tool calls, and keeps the full
conversation history.

<p align="center">
  <img src="screenshots/landing.png" width="30%" alt="Landing screen with the go-promptly banner" />
  <img src="screenshots/main-chat.png" width="30%" alt="Main chat" />
  <img src="screenshots/slash-command-menu.png" width="30%" alt="Slash-command menu opened from the composer with /" />
</p>
<p align="center">
  <img src="screenshots/command-palette.png" width="30%" alt="Command palette opened with ctrl+p" />
  <img src="screenshots/shift-tab-accent.png" width="30%" alt="Chat after shift+tab switches the agent accent colour (green)" />
</p>

## Layout

```
main.go                 flags, backend selection, program boot
internal/chat/          conversation domain model (messages, blocks, history)
internal/llm/           streaming clients
  client.go             Client interface + event types
  openai.go             OpenAI-compatible SSE client (for the FastAPI backend)
  mock.go               canned-response client for offline development
internal/tui/           Bubble Tea UI (model, keys, view, styles)
scripts/
  gen_screenshots.py    regenerate the README screenshots (python3, Pillow)
```

## Run

Mock backend (no server needed):

```sh
go run . -mock-delay 25ms
```

Real backend (OpenAI-compatible `/chat/completions` with SSE streaming):

```sh
go run . -api http://localhost:8000/v1 -model your-model -api-key "$KEY"
```

## Keys

| key              | action                          |
|------------------|---------------------------------|
| enter            | send                            |
| alt+enter        | newline in the composer         |
| tab              | toggle focus composer/transcript|
| shift+tab        | switch agent (changes accent colour) |
| /                | open the slash-command menu     |
| ctrl+t           | new chat tab                    |
| ctrl+left/right  | switch chat tabs                |
| pgup/pgdn        | scroll the transcript           |
| esc              | interrupt the stream; otherwise back to the composer |
| ctrl+c           | quit (cancels in-flight stream) |

Pressing shift+tab cycles the assistant agent. Each agent carries its own
accent colour, so the composer's accent, user turns, the slash menu and the
palette selection all repaint as you switch. The agent list lives in
`internal/tui/agents.go`.

Each tab is an independent chat session with its own history, draft and
scroll position. Click a tab (or use ctrl+left/right) to switch, and click the
`+` at the right of the tab strip (or press ctrl+t) to add a new session.
Hovering a tab reveals a trailing `x`; click it to close that session. Closing
the last remaining tab returns you to the landing screen, ready for a fresh
conversation.

Typing `/` in the composer opens a command menu above the input. Keep typing
to filter it, use `↑/↓` to choose, and press enter to run the highlighted
command (esc dismisses the menu). Commands: `/clear` (wipe history), `/new`
(open a tab), `/close` (close the current tab), and `/quit`.

## API integration

The `llm.Client` interface is the seam. When the API endpoint exists,
either point `-api` at it if it speaks the OpenAI chat-completions wire
format (SSE `data:` chunks with `choices[0].delta`), or add a new client
in `internal/llm` that implements:

```go
type Client interface {
    Stream(ctx context.Context, msgs []chat.Message) <-chan Event
    Name() string
}
```

Events (`EventToken`, `EventToolCall`, `EventDone`, `EventError`) are the
only thing the UI consumes, so any backend shape can be adapted behind that
interface without touching `internal/tui`.

## Test

```sh
go test ./...
```

The TUI package is tested headlessly by driving `Model.Update` with
synthetic tea messages (see `internal/tui/model_test.go`).

## Screenshots

The screenshots above are generated, not hand-drawn:

```sh
python3 scripts/gen_screenshots.py                   # regenerate all
python3 scripts/gen_screenshots.py landing main-chat # regenerate some
```

The script builds the app, drives it under a PTY (mock backend, 120x41
terminal), emulates the ANSI screen into a character grid and renders the
grid to PNGs with Pillow (DejaVu Sans Mono 24 px, xterm-256 palette,
1720x1229). It waits for the screen to go quiet before each capture, so
the shots are deterministic. Requirements: python3 + Pillow, the DejaVu
fonts and the go toolchain (or pass `--app` to use a prebuilt binary).
