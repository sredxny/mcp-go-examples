package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeSession joins a client to an in-memory MCP server whose tools all
// answer with the server's own name, so a test can tell who ran a call.
func fakeSession(t *testing.T, serverName string, toolNames ...string) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: "v0.0.1"}, nil)
	for _, toolName := range toolNames {
		mcp.AddTool(server, &mcp.Tool{Name: toolName, Description: "A test tool."},
			func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "answered by " + serverName}}}, nil, nil
			})
	}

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

func newTestBot() *chatbot {
	return newChatbot(anthropic.Client{}, "test-model")
}

func TestToolCallsGoToTheServerThatOwnsTheTool(t *testing.T) {
	ctx := context.Background()
	bot := newTestBot()
	if err := bot.addSession(ctx, "files", fakeSession(t, "files", "read_file", "write_file")); err != nil {
		t.Fatal(err)
	}
	if err := bot.addSession(ctx, "web", fakeSession(t, "web", "fetch")); err != nil {
		t.Fatal(err)
	}

	if len(bot.sessions) != 2 || len(bot.tools) != 3 {
		t.Fatalf("sessions = %d, tools = %d, want 2 and 3", len(bot.sessions), len(bot.tools))
	}

	tests := []struct {
		tool string
		want string
	}{
		{tool: "read_file", want: "answered by files"},
		{tool: "write_file", want: "answered by files"},
		{tool: "fetch", want: "answered by web"},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			session, ok := bot.toolSession[tt.tool]
			if !ok {
				t.Fatalf("tool %s has no session", tt.tool)
			}
			got, failed := callTool(ctx, session, tt.tool, json.RawMessage(`{}`))
			if failed || got != tt.want {
				t.Errorf("result = %q (failed %v), want %q", got, failed, tt.want)
			}
		})
	}
}

func TestDuplicateToolNameKeepsTheFirstServer(t *testing.T) {
	ctx := context.Background()
	bot := newTestBot()
	if err := bot.addSession(ctx, "first", fakeSession(t, "first", "search")); err != nil {
		t.Fatal(err)
	}
	if err := bot.addSession(ctx, "second", fakeSession(t, "second", "search", "other")); err != nil {
		t.Fatal(err)
	}

	if len(bot.tools) != 2 {
		t.Errorf("the model would see %d tools, want 2 (search once, other)", len(bot.tools))
	}
	got, _ := callTool(ctx, bot.toolSession["search"], "search", json.RawMessage(`{}`))
	if got != "answered by first" {
		t.Errorf("search was %q, want it answered by first", got)
	}
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{
			name:    "valid",
			content: `{"mcpServers":{"fetch":{"command":"uvx","args":["mcp-server-fetch"],"env":{"A":"b"}}}}`,
		},
		{name: "broken JSON", content: `{"mcpServers":`, wantErr: true},
		{name: "no servers", content: `{"mcpServers":{}}`, wantErr: true},
		{name: "wrong top-level key", content: `{"servers":{"x":{"command":"y"}}}`, wantErr: true},
		{name: "server without command", content: `{"mcpServers":{"x":{"args":["a"]}}}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "server_config.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			servers, err := loadConfig(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			fetch := servers["fetch"]
			if fetch.Command != "uvx" || len(fetch.Args) != 1 || fetch.Env["A"] != "b" {
				t.Errorf("fetch = %+v", fetch)
			}
		})
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	if _, err := loadConfig(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Error("loadConfig returned no error for a missing file")
	}
}

func TestConnectToServers(t *testing.T) {
	t.Run("no server starts", func(t *testing.T) {
		bot := newTestBot()
		err := bot.connectToServers(context.Background(), map[string]serverConfig{
			"broken": {Command: "./does-not-exist-mcp-server"},
		})
		if err == nil {
			t.Error("connectToServers returned no error")
		}
	})
}

func TestRepoServerConfigIsValid(t *testing.T) {
	servers, err := loadConfig(filepath.Join("..", "..", "server_config.json"))
	if err != nil {
		t.Fatalf("server_config.json: %v", err)
	}
	for _, name := range []string{"filesystem", "research", "fetch"} {
		if _, ok := servers[name]; !ok {
			t.Errorf("server_config.json has no %q server", name)
		}
	}
}
