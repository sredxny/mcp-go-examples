// Command research-server is the Go version of research_server.py from the
// lessons "Creating an MCP Server" and "Adding Prompt and Resource Features".
//
// It takes the two functions of the chatbot lesson and puts them behind the
// MCP protocol. The server knows nothing about any model: it only answers
// requests from a client. It offers the three kinds of things MCP defines:
//
//   - tools (this file): actions the model may ask to run;
//   - resources (resources.go): read-only data the application may read;
//   - prompts (prompts.go): ready-made instructions the user may pick.
package main

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

// searchInput and extractInput describe the arguments of each tool. In Python,
// FastMCP reads the function signature and its docstring to build the JSON
// schema. In Go the SDK reads these structs: the "json" tag gives the argument
// name, the "jsonschema" tag gives its description, and "omitempty" makes the
// argument optional.
type searchInput struct {
	Topic      string `json:"topic" jsonschema:"The topic to search for"`
	MaxResults int    `json:"max_results,omitempty" jsonschema:"Maximum number of results to retrieve (default 5)"`
}

type extractInput struct {
	PaperID string `json:"paper_id" jsonschema:"The ID of the paper to look for"`
}

func main() {
	// Standard output carries the protocol messages, so logs go to standard error.
	log.SetOutput(os.Stderr)

	dir := os.Getenv("PAPERS_DIR")
	if dir == "" {
		dir = papers.DefaultDir
	}
	server := newServer(papers.NewStore(dir))

	// mcp.run(transport="stdio") in Python. The client starts this program
	// and talks to it over its standard input and output; no port is opened.
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatalf("research server stopped: %v", err)
	}
}

// newServer builds the MCP server and registers its tools, resources and prompt.
func newServer(store *papers.Store) *mcp.Server {
	// mcp = FastMCP("research") in Python.
	server := mcp.NewServer(&mcp.Implementation{Name: "research", Version: "v0.1.0"}, nil)

	// Each AddTool call is one @mcp.tool() decorator.
	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_papers",
		Description: "Search for papers on arXiv based on a topic and store their information.",
	}, searchPapers(store))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "extract_info",
		Description: "Search for information about a specific paper across all topic directories.",
	}, extractInfo(store))

	addResources(server, store)
	addPrompts(server)

	return server
}

// searchPapers returns the handler of the search_papers tool. The SDK has
// already decoded and validated the arguments against the schema when the
// handler runs. An error returned here reaches the client as a tool result
// marked as an error; it does not stop the server.
func searchPapers(store *papers.Store) mcp.ToolHandlerFor[searchInput, any] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
		ids, err := store.Search(ctx, in.Topic, in.MaxResults)
		if err != nil {
			return nil, nil, err
		}
		if len(ids) == 0 {
			return textResult("The search didn't return any papers."), nil, nil
		}
		return textResult(strings.Join(ids, ", ")), nil, nil
	}
}

// extractInfo returns the handler of the extract_info tool.
func extractInfo(store *papers.Store) mcp.ToolHandlerFor[extractInput, any] {
	return func(_ context.Context, _ *mcp.CallToolRequest, in extractInput) (*mcp.CallToolResult, any, error) {
		info, err := store.Extract(in.PaperID)
		if err != nil {
			return nil, nil, err
		}
		return textResult(info), nil, nil
	}
}

// textResult wraps plain text in the shape MCP uses for a tool result.
func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
