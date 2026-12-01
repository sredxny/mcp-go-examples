package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type echoInput struct {
	Text  string `json:"text" jsonschema:"The text to send back"`
	Times int    `json:"times,omitempty" jsonschema:"How many times to repeat it"`
}

// connectToFakeServer joins a client to a small in-memory MCP server, so the
// client code is tested without starting a process or calling arXiv.
func connectToFakeServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "v0.0.1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "echo", Description: "Send the text back."},
		func(_ context.Context, _ *mcp.CallToolRequest, in echoInput) (*mcp.CallToolResult, any, error) {
			if in.Text == "fail" {
				return nil, nil, errors.New("the tool failed")
			}
			text := strings.Repeat(in.Text, max(in.Times, 1))
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})

	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0.0.1"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestListToolsConvertsToAnthropicFormat(t *testing.T) {
	tools, err := listTools(context.Background(), connectToFakeServer(t))
	if err != nil {
		t.Fatalf("listTools: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("got %d tools, want 1", len(tools))
	}

	// Check what would really be sent to the Anthropic API.
	data, err := json.Marshal(tools[0])
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
		} `json:"input_schema"`
	}
	if err := json.Unmarshal(data, &sent); err != nil {
		t.Fatal(err)
	}

	if sent.Name != "echo" || sent.Description != "Send the text back." {
		t.Errorf("name/description = %q/%q", sent.Name, sent.Description)
	}
	if sent.InputSchema.Type != "object" || !reflect.DeepEqual(sent.InputSchema.Required, []string{"text"}) {
		t.Errorf("schema type/required = %q/%v", sent.InputSchema.Type, sent.InputSchema.Required)
	}
	if got := sent.InputSchema.Properties["text"]["description"]; got != "The text to send back" {
		t.Errorf("text description = %v", got)
	}
	if got := sent.InputSchema.Properties["times"]["type"]; got != "integer" {
		t.Errorf("times type = %v", got)
	}
}

func TestCallTool(t *testing.T) {
	session := connectToFakeServer(t)

	tests := []struct {
		name       string
		tool       string
		input      string
		want       string
		wantFailed bool
	}{
		{name: "tool runs", tool: "echo", input: `{"text":"ab","times":2}`, want: "abab"},
		{name: "tool reports a failure", tool: "echo", input: `{"text":"fail"}`, want: "the tool failed", wantFailed: true},
		{name: "missing required argument", tool: "echo", input: `{}`, wantFailed: true},
		{name: "unknown tool", tool: "nope", input: `{}`, wantFailed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, failed := callTool(context.Background(), session, tt.tool, json.RawMessage(tt.input))
			if failed != tt.wantFailed {
				t.Errorf("failed = %v, want %v (result %q)", failed, tt.wantFailed, got)
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("result = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestConnectErrors(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{name: "empty command", command: "   "},
		{name: "program does not exist", command: "./does-not-exist-research-server"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bot := &chatbot{}
			if err := bot.connect(context.Background(), tt.command); err == nil {
				t.Error("connect returned no error")
			}
		})
	}
}
