package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

// toolSchemas is the "tools" list of the lesson: for each tool, the name, a
// description and the JSON schema of its input. This is all the model ever
// sees of a tool. It never runs the Go code, it only asks us to run it.
func toolSchemas() []anthropic.ToolUnionParam {
	searchPapers := anthropic.ToolParam{
		Name:        "search_papers",
		Description: anthropic.String("Search for papers on arXiv based on a topic and store their information."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{
				"topic": map[string]any{
					"type":        "string",
					"description": "The topic to search for",
				},
				"max_results": map[string]any{
					"type":        "integer",
					"description": "Maximum number of results to retrieve",
					"default":     papers.DefaultMaxResults,
				},
			},
			Required: []string{"topic"},
		},
	}

	extractInfo := anthropic.ToolParam{
		Name:        "extract_info",
		Description: anthropic.String("Search for information about a specific paper across all topic directories."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{
				"paper_id": map[string]any{
					"type":        "string",
					"description": "The ID of the paper to look for",
				},
			},
			Required: []string{"paper_id"},
		},
	}

	return []anthropic.ToolUnionParam{{OfTool: &searchPapers}, {OfTool: &extractInfo}}
}

// executeTool is execute_tool plus the mapping_tool_function dictionary of the
// lesson. Python looks the function up by name and calls it with **tool_args;
// Go has no such call, so each case decodes the JSON input into a typed struct
// and calls the function itself. The result always goes back as text.
func executeTool(ctx context.Context, store *papers.Store, name string, input json.RawMessage) (string, error) {
	switch name {
	case "search_papers":
		var args struct {
			Topic      string `json:"topic"`
			MaxResults int    `json:"max_results"`
		}
		if err := json.Unmarshal(input, &args); err != nil {
			return "", fmt.Errorf("decode search_papers input: %w", err)
		}
		ids, err := store.Search(ctx, args.Topic, args.MaxResults)
		if err != nil {
			return "", err
		}
		if len(ids) == 0 {
			return "The operation completed but didn't return any results.", nil
		}
		return strings.Join(ids, ", "), nil

	case "extract_info":
		var args struct {
			PaperID string `json:"paper_id"`
		}
		if err := json.Unmarshal(input, &args); err != nil {
			return "", fmt.Errorf("decode extract_info input: %w", err)
		}
		return store.Extract(args.PaperID)

	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}
