# mcp-go-examples

Go versions of the code from the DeepLearning.AI course
[MCP: Build Rich-Context AI Apps with Anthropic](https://learn.deeplearning.ai/courses/mcp-build-rich-context-ai-apps-with-anthropic).
The course is taught in Python. Each lesson is rewritten here in Go, with
comments that point back to the Python it replaces.

This is a personal study project. It is not affiliated with DeepLearning.AI or
Anthropic. The code was written from the lesson videos, not copied from the
course notebooks.

## Lessons

| Lesson | Program | What it shows |
|---|---|---|
| Chatbot Example | `cmd/chatbot` | A chatbot with two tools written inside it. The tool-use loop: the model asks for a tool, the program runs it and sends the result back. |
| Creating an MCP Server | `cmd/research-server` | The same two tools behind an MCP server that talks over stdio. |
| Creating an MCP Client | `cmd/mcp-chatbot` | The chatbot with its tools removed. It starts the server, reads its tool list and forwards the model's tool calls to it. |

The tools themselves (`search_papers` and `extract_info`) live in
`internal/papers`. They search [arXiv](https://arxiv.org) and save what they
find under `papers/`.

## Requirements

- Go 1.26 or later.
- An Anthropic API key for the two chatbots. The server needs no key.
- Node.js, only to run the MCP Inspector.

## Build and test

```bash
go test ./...
go build -o bin/ ./cmd/...
```

The tests need no API key and no network: arXiv and the MCP server are
replaced by local stand-ins.

## Run

### The MCP server

A stdio server prints nothing when started alone; it waits for a client. Use
the MCP Inspector as the client:

```bash
npx @modelcontextprotocol/inspector ./bin/research-server
```

Open the URL it prints, press **Connect**, open the **Tools** tab and press
**List Tools**. Or stay in the terminal:

```bash
npx @modelcontextprotocol/inspector --cli ./bin/research-server --method tools/list
```

### The chatbots

```bash
export ANTHROPIC_API_KEY=...
go run ./cmd/chatbot        # tools inside the chatbot
go run ./cmd/mcp-chatbot    # tools on the MCP server (build the server first)
```

Then ask, for example, `Search for 2 papers on physics and summarise the first one`.
Type `quit` to leave.

## Configuration

| Setting | Used by | Default | Meaning |
|---|---|---|---|
| `ANTHROPIC_API_KEY` | chatbots | none, required | Key for the Anthropic API. See `.env.example`. |
| `ANTHROPIC_MODEL` | chatbots | `claude-opus-5-5` | Model to use. |
| `PAPERS_DIR` | `research-server` | `papers` | Folder where papers are saved. |
| `-server` flag | `mcp-chatbot` | `./bin/research-server` | Command that starts the MCP server. |

## Differences from the course

- The course uses Claude 3.7 Sonnet. These programs default to a current model.
- The Python `arxiv` package is replaced by a direct call to the arXiv HTTP API.
- The MCP code uses the official [Go SDK](https://github.com/modelcontextprotocol/go-sdk).
  Where Python builds a tool's schema from the function signature and docstring,
  Go builds it from a struct and its tags.
- Go needs no `asyncio` or `nest_asyncio`.
