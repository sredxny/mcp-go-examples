package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// listTools asks the MCP server which tools it has (tools/list) and converts
// each one into the shape the Anthropic API expects.
//
// In the first chatbot this list was written by hand in toolSchemas(). Now the
// chatbot learns it from the server at start-up, so a tool added to the server
// reaches the model with no change here. Both sides describe a tool with the
// same three things (name, description, JSON schema of the input), which is
// why the conversion is so small.
func listTools(ctx context.Context, session *mcp.ClientSession) ([]anthropic.ToolUnionParam, error) {
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list the server tools: %w", err)
	}

	tools := make([]anthropic.ToolUnionParam, 0, len(res.Tools))
	for _, tool := range res.Tools {
		schema, err := inputSchema(tool)
		if err != nil {
			return nil, err
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name:        tool.Name,
			Description: anthropic.String(tool.Description),
			InputSchema: schema,
		}})
	}
	return tools, nil
}

// inputSchema copies the JSON schema of an MCP tool into the Anthropic type.
// The schema arrives as generic JSON, so it goes through JSON once more to
// pick out the two parts the Anthropic type has fields for.
func inputSchema(tool *mcp.Tool) (anthropic.ToolInputSchemaParam, error) {
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return anthropic.ToolInputSchemaParam{}, fmt.Errorf("encode schema of tool %s: %w", tool.Name, err)
	}
	var schema struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return anthropic.ToolInputSchemaParam{}, fmt.Errorf("decode schema of tool %s: %w", tool.Name, err)
	}
	return anthropic.ToolInputSchemaParam{Properties: schema.Properties, Required: schema.Required}, nil
}

// callTool replaces executeTool of the first chatbot. There, a switch called
// the Go function directly. Here the chatbot has no tool code at all: it sends
// the name and the arguments chosen by the model to the server (tools/call)
// and returns the text that comes back.
//
// The second result says whether the tool failed, so the model can be told.
func callTool(ctx context.Context, session *mcp.ClientSession, name string, input json.RawMessage) (string, bool) {
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		// The request itself failed: unknown tool, bad arguments, lost server.
		return err.Error(), true
	}

	var parts []string
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n"), res.IsError
}
