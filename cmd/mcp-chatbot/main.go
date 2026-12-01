// Command mcp-chatbot is the Go version of mcp_chatbot.py from the lesson
// "Creating an MCP Client".
//
// It is the chatbot of the first lesson with its tools taken out. At start-up
// it launches the research server as a child process, asks it for its tools
// and gives that list to the model. When the model asks for a tool, the
// chatbot forwards the call to the server instead of running Go code itself.
//
//	you  <->  mcp-chatbot  <->  Claude            (HTTPS, needs the API key)
//	               |
//	               +-------->  research-server    (stdio, child process)
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// The lesson uses Claude 3.7 Sonnet, which is an old model.
	// Set ANTHROPIC_MODEL to use another one.
	defaultModel = "claude-opus-5-5"
	maxTokens    = 16000
	// The lesson starts the server with "uv run research_server.py".
	defaultServer = "./bin/research-server"
)

// chatbot is the MCP_ChatBot class of the lesson. session and tools are empty
// until the connection to the server is made.
type chatbot struct {
	client  anthropic.Client
	model   string
	session *mcp.ClientSession
	tools   []anthropic.ToolUnionParam
}

func main() {
	server := flag.String("server", defaultServer, "command that starts the MCP server (may include arguments)")
	flag.Parse()

	if err := run(context.Background(), *server); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, serverCommand string) error {
	if os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY is not set (see .env.example)")
	}
	model := os.Getenv("ANTHROPIC_MODEL")
	if model == "" {
		model = defaultModel
	}

	bot := &chatbot{client: anthropic.NewClient(), model: model}
	if err := bot.connect(ctx, serverCommand); err != nil {
		return err
	}
	// Closing the session closes the server's standard input, which stops it.
	defer bot.session.Close()

	return bot.chatLoop(ctx)
}

// connect is the first half of connect_to_server_and_run: start the server,
// do the handshake and read its list of tools.
func (b *chatbot) connect(ctx context.Context, serverCommand string) error {
	args := strings.Fields(serverCommand)
	if len(args) == 0 {
		return fmt.Errorf("the server command is empty")
	}

	// StdioServerParameters + stdio_client in Python. The transport runs the
	// command and keeps its standard input and output as the two "streams".
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stderr = os.Stderr // The server's logs show up in this terminal.
	transport := &mcp.CommandTransport{Command: cmd}

	// ClientSession + session.initialize() in Python. Connect starts the
	// process and does the initialize handshake in one call.
	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-chatbot", Version: "v0.1.0"}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("start MCP server %q (build it first: go build -o bin/research-server ./cmd/research-server): %w", serverCommand, err)
	}

	tools, err := listTools(ctx, session)
	if err != nil {
		_ = session.Close()
		return err
	}

	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.OfTool.Name)
	}
	fmt.Println("Connected to server with tools:", strings.Join(names, ", "))

	b.session = session
	b.tools = tools
	return nil
}

// chatLoop is chat_loop: read a question, answer it, repeat until "quit".
func (b *chatbot) chatLoop(ctx context.Context) error {
	fmt.Println("Type your queries or 'quit' to exit.")
	input := bufio.NewScanner(os.Stdin)

	for {
		fmt.Print("\nQuery: ")
		if !input.Scan() {
			return input.Err() // End of input (Ctrl+D) gives a nil error.
		}
		query := strings.TrimSpace(input.Text())
		if strings.EqualFold(query, "quit") {
			return nil
		}
		if query == "" {
			continue
		}
		if err := b.processQuery(ctx, query); err != nil {
			fmt.Println("\nError:", err)
		}
	}
}

// processQuery is process_query. The loop is the same as in the first
// chatbot; the only difference is inside handleContent.
func (b *chatbot) processQuery(ctx context.Context, query string) error {
	messages := []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock(query)),
	}

	for {
		resp, err := b.client.Messages.New(ctx, anthropic.MessageNewParams{
			Model:     b.model,
			MaxTokens: maxTokens,
			Tools:     b.tools,
			Messages:  messages,
		})
		if err != nil {
			return fmt.Errorf("call the model: %w", err)
		}

		messages = append(messages, resp.ToParam())
		toolResults := b.handleContent(ctx, resp.Content)

		switch resp.StopReason {
		case anthropic.StopReasonToolUse:
			messages = append(messages, anthropic.NewUserMessage(toolResults...))
		case anthropic.StopReasonMaxTokens:
			return fmt.Errorf("the answer was cut at %d tokens", maxTokens)
		case anthropic.StopReasonRefusal:
			return fmt.Errorf("the model declined to answer this query")
		default:
			return nil // end_turn: the model is done.
		}
	}
}

// handleContent prints the text blocks of an answer and, for each tool the
// model asked for, sends the call to the MCP server.
func (b *chatbot) handleContent(ctx context.Context, content []anthropic.ContentBlockUnion) []anthropic.ContentBlockParamUnion {
	var toolResults []anthropic.ContentBlockParamUnion

	for _, block := range content {
		switch block := block.AsAny().(type) {
		case anthropic.TextBlock:
			fmt.Println(block.Text)

		case anthropic.ToolUseBlock:
			fmt.Printf("Calling tool %s with args %s\n", block.Name, block.Input)

			// This line is the lesson: session.call_tool(...) in Python.
			result, failed := callTool(ctx, b.session, block.Name, block.Input)
			toolResults = append(toolResults, anthropic.NewToolResultBlock(block.ID, result, failed))
		}
	}
	return toolResults
}
