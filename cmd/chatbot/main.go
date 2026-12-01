// Command chatbot is the Go version of the "Chatbot Example" lesson of the
// course "MCP: Build Rich-Context AI Apps with Anthropic".
//
// There is no MCP here yet. It is a plain chatbot with two tools, and the
// point of the lesson is the loop in processQuery:
//
//  1. send the question and the tool schemas to the model;
//  2. if the model answers with a tool_use block, run that tool ourselves;
//  3. send the result back as a tool_result block and ask again;
//  4. stop when the model answers with text only.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

const (
	// The lesson uses claude-3-7-sonnet-20250219, which is an old model.
	// Set ANTHROPIC_MODEL to use another one.
	defaultModel = "claude-opus-5-5"
	maxTokens    = 16000
)

// chatbot holds what the Python notebook keeps in global variables.
type chatbot struct {
	client anthropic.Client
	model  string
	tools  []anthropic.ToolUnionParam
	store  *papers.Store
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	if os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		return fmt.Errorf("ANTHROPIC_API_KEY is not set (see .env.example)")
	}
	model := os.Getenv("ANTHROPIC_MODEL")
	if model == "" {
		model = defaultModel
	}

	bot := &chatbot{
		// NewClient reads ANTHROPIC_API_KEY, like anthropic.Anthropic() in Python.
		client: anthropic.NewClient(),
		model:  model,
		tools:  toolSchemas(),
		store:  papers.NewStore(papers.DefaultDir),
	}
	return bot.chatLoop(context.Background())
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
		// As in the lesson, a failed query is printed and the chat goes on.
		if err := b.processQuery(ctx, query); err != nil {
			fmt.Println("\nError:", err)
		}
	}
}

// processQuery is process_query. As in the lesson, every query starts a new
// conversation: the chatbot does not remember the previous question.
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

		// The model's answer goes into the history first: the tool results we
		// send next must come right after the tool_use blocks they answer.
		messages = append(messages, resp.ToParam())
		toolResults := b.handleContent(ctx, resp.Content)

		switch resp.StopReason {
		case anthropic.StopReasonToolUse:
			// All the results of one turn go back in a single user message.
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

// handleContent prints the text blocks of an answer and runs the tools the
// model asked for. It returns one tool_result block per tool_use block.
func (b *chatbot) handleContent(ctx context.Context, content []anthropic.ContentBlockUnion) []anthropic.ContentBlockParamUnion {
	var toolResults []anthropic.ContentBlockParamUnion

	for _, block := range content {
		switch block := block.AsAny().(type) {
		case anthropic.TextBlock:
			fmt.Println(block.Text)

		case anthropic.ToolUseBlock:
			fmt.Printf("Calling tool %s with args %s\n", block.Name, block.Input)

			result, err := executeTool(ctx, b.store, block.Name, block.Input)
			if err != nil {
				// A failed tool is still answered, marked as an error, so the
				// model can explain the problem or try something else.
				result = err.Error()
			}
			toolResults = append(toolResults, anthropic.NewToolResultBlock(block.ID, result, err != nil))
		}
	}
	return toolResults
}
