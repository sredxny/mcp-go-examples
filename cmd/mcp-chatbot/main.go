// Command mcp-chatbot is the Go version of mcp_chatbot.py from the lessons
// "Creating an MCP Client", "Connecting the MCP Chatbot to Reference Servers"
// and "Adding Prompt and Resource Features".
//
// It is the chatbot of the first lesson with its tools taken out. At start-up
// it reads server_config.json, launches every MCP server listed there as a
// child process, asks each for its tools and gives the combined list to the
// model. When the model asks for a tool, the chatbot forwards the call to the
// server that owns it. The user can also read a server's resources with
// "@name" and run its prompts with "/prompt" (see commands.go).
//
//	you  <->  mcp-chatbot  <->  Claude            (HTTPS, needs the API key)
//	               |
//	               +-------->  research-server    (stdio, our own server)
//	               +-------->  filesystem server  (stdio, reference server)
//	               +-------->  fetch server       (stdio, reference server)
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// The lesson uses Claude 3.7 Sonnet, which is an old model.
	// Set ANTHROPIC_MODEL to use another one.
	defaultModel  = "claude-opus-5-5"
	maxTokens     = 16000
	defaultConfig = "server_config.json"
)

// chatbot is the MCP_ChatBot class of the lesson. Everything after model is
// empty until the connections are made.
//
// Python keeps one dictionary that maps tool names, prompt names and resource
// URIs to sessions. Here each kind has its own map, so a tool and a prompt
// with the same name (the fetch server has both, called "fetch") cannot
// overwrite each other.
type chatbot struct {
	client anthropic.Client
	model  string
	// sessions holds one connection per MCP server.
	sessions []*mcp.ClientSession

	// tools is every tool of every server, in the shape the model expects.
	tools []anthropic.ToolUnionParam
	// toolSession says which server owns each tool name.
	toolSession map[string]*mcp.ClientSession

	// prompts is every prompt of every server, kept to show with /prompts.
	prompts []*mcp.Prompt
	// promptSession says which server owns each prompt name.
	promptSession map[string]*mcp.ClientSession

	// resourceSession says which server owns each fixed resource URI.
	resourceSession map[string]*mcp.ClientSession
	// templates says which server owns each family of resource URIs.
	templates []resourceTemplate
}

// resourceTemplate is one templated resource, such as papers://{topic}.
// prefix is the fixed part before the first "{": here "papers://".
type resourceTemplate struct {
	prefix  string
	session *mcp.ClientSession
}

func newChatbot(client anthropic.Client, model string) *chatbot {
	return &chatbot{
		client:          client,
		model:           model,
		toolSession:     map[string]*mcp.ClientSession{},
		promptSession:   map[string]*mcp.ClientSession{},
		resourceSession: map[string]*mcp.ClientSession{},
	}
}

func main() {
	configPath := flag.String("config", defaultConfig, "JSON file that lists the MCP servers to start")
	flag.Parse()

	if err := run(context.Background(), *configPath); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, configPath string) error {
	if os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY is not set (see .env.example)")
	}
	model := os.Getenv("ANTHROPIC_MODEL")
	if model == "" {
		model = defaultModel
	}

	servers, err := loadConfig(configPath)
	if err != nil {
		return err
	}

	bot := newChatbot(anthropic.NewClient(), model)
	// Whatever happens next, stop the servers that did start.
	defer bot.close()

	if err := bot.connectToServers(ctx, servers); err != nil {
		return err
	}
	return bot.chatLoop(ctx)
}

// chatLoop is chat_loop: read a line, act on it, repeat until "quit".
func (b *chatbot) chatLoop(ctx context.Context) error {
	fmt.Println("Type your queries or 'quit' to exit.")
	fmt.Println("Use @folders to see the saved topics and @<topic> to see its papers.")
	fmt.Println("Use /prompts to list prompts and /prompt <name> <arg=value> to run one.")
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
		if err := b.handleInput(ctx, query); err != nil {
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
// model asked for, sends the call to the MCP server that owns that tool.
func (b *chatbot) handleContent(ctx context.Context, content []anthropic.ContentBlockUnion) []anthropic.ContentBlockParamUnion {
	var toolResults []anthropic.ContentBlockParamUnion

	for _, block := range content {
		switch block := block.AsAny().(type) {
		case anthropic.TextBlock:
			fmt.Println(block.Text)

		case anthropic.ToolUseBlock:
			fmt.Printf("Calling tool %s with args %s\n", block.Name, block.Input)

			// The model only gives a tool name. toolSession turns that name
			// into the right server: self.tool_to_session[tool_name] in Python.
			result, failed := fmt.Sprintf("no server offers a tool named %s", block.Name), true
			if session, ok := b.toolSession[block.Name]; ok {
				result, failed = callTool(ctx, session, block.Name, block.Input)
			}
			toolResults = append(toolResults, anthropic.NewToolResultBlock(block.ID, result, failed))
		}
	}
	return toolResults
}
