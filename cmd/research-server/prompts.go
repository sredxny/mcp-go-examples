package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

// A prompt is a ready-made instruction text with blanks to fill in. The
// server's author knows how its tools are best used, so they ship that
// knowledge as a prompt and the user does not have to write it. The user
// picks it ("/prompt generate_search_prompt topic=math"), the client asks the
// server for the filled-in text, and that text is sent to the model as if the
// user had typed it.
const searchPromptName = "generate_search_prompt"

// addPrompts registers the prompt of the lesson: @mcp.prompt() in Python.
// Prompt arguments are always text; the server converts them itself.
func addPrompts(server *mcp.Server) {
	server.AddPrompt(&mcp.Prompt{
		Name:        searchPromptName,
		Description: "Generate a prompt that makes the model find and discuss academic papers on a topic.",
		Arguments: []*mcp.PromptArgument{
			{Name: "topic", Description: "The topic to search for", Required: true},
			{Name: "num_papers", Description: fmt.Sprintf("How many papers to find (default %d)", papers.DefaultMaxResults)},
		},
	}, searchPrompt)
}

// searchPrompt fills the template in. It only builds text: it does not call
// the model and does not run any tool.
func searchPrompt(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	topic := req.Params.Arguments["topic"]
	if topic == "" {
		return nil, fmt.Errorf("argument topic is required")
	}

	numPapers := papers.DefaultMaxResults
	if raw := req.Params.Arguments["num_papers"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("argument num_papers must be a positive number, got %q", raw)
		}
		numPapers = n
	}

	text := fmt.Sprintf(`Find %[2]d academic papers about "%[1]s" with the search_papers tool.

Steps:
1. Call search_papers with topic "%[1]s" and max_results %[2]d.
2. For each paper ID returned, call extract_info and note:
   - the title, the authors and the publication date;
   - the main findings and what is new in the paper;
   - the methods used;
   - how it relates to "%[1]s".
3. Then write an overview of the topic:
   - the current state of research on "%[1]s";
   - themes and trends the papers share;
   - gaps and open questions;
   - which papers look most influential.

Use headings and bullet points. Give the details of each paper first and the
overview of "%[1]s" after them.`, topic, numPapers)

	return &mcp.GetPromptResult{
		Description: fmt.Sprintf("Search and discuss %d papers on %s", numPapers, topic),
		Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: text}},
		},
	}, nil
}
