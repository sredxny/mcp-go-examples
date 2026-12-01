package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverConfig is one entry of server_config.json: the command that starts an
// MCP server. It is StdioServerParameters in Python.
type serverConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

// loadConfig reads server_config.json. The file uses the same "mcpServers"
// layout as Claude Desktop and other MCP clients, so an entry copied from a
// server's documentation works here unchanged.
func loadConfig(path string) (map[string]serverConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read server config: %w", err)
	}
	var file struct {
		Servers map[string]serverConfig `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if len(file.Servers) == 0 {
		return nil, fmt.Errorf("%s lists no servers under \"mcpServers\"", path)
	}
	for name, server := range file.Servers {
		if server.Command == "" {
			return nil, fmt.Errorf("%s: server %q has no command", path, name)
		}
	}
	return file.Servers, nil
}

// connectToServers is connect_to_servers: one connection per configured
// server. A server that fails to start is reported and skipped, so one broken
// entry does not take the others down. It is an error only if none connects.
func (b *chatbot) connectToServers(ctx context.Context, servers map[string]serverConfig) error {
	// Go maps have no order. Sorting keeps the tool list the same on every run.
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if err := b.connectToServer(ctx, name, servers[name]); err != nil {
			fmt.Printf("Failed to connect to %s: %v\n", name, err)
		}
	}
	if len(b.sessions) == 0 {
		return fmt.Errorf("no MCP server could be started")
	}
	return nil
}

// connectToServer is connect_to_server: start one server as a child process,
// do the handshake and register its tools.
func (b *chatbot) connectToServer(ctx context.Context, name string, server serverConfig) error {
	cmd := exec.Command(server.Command, server.Args...)
	cmd.Stderr = os.Stderr // The server's logs show up in this terminal.
	// The server gets this program's environment plus what the config adds.
	cmd.Env = os.Environ()
	for key, value := range server.Env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "mcp-chatbot", Version: "v0.2.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return fmt.Errorf("start %q: %w", server.Command, err)
	}
	if err := b.addSession(ctx, name, session); err != nil {
		_ = session.Close()
		return err
	}
	return nil
}

// addSession asks a connected server for its tools and records, for each one,
// which session it came from. That record (toolSession) is what lets
// handleContent send a tool call to the right server later.
func (b *chatbot) addSession(ctx context.Context, name string, session *mcp.ClientSession) error {
	tools, err := listTools(ctx, session)
	if err != nil {
		return err
	}

	var added []string
	for _, tool := range tools {
		toolName := tool.OfTool.Name
		if _, taken := b.toolSession[toolName]; taken {
			// The model picks tools by name only, so two servers cannot both
			// offer the same name. The first server keeps it.
			fmt.Printf("Skipping tool %s of %s: another server already has that name\n", toolName, name)
			continue
		}
		b.toolSession[toolName] = session
		b.tools = append(b.tools, tool)
		added = append(added, toolName)
	}

	b.sessions = append(b.sessions, session)
	fmt.Printf("Connected to %s with tools: %v\n", name, added)
	return nil
}

// close is cleanup: it ends every session, which stops every child process.
// Python needs an AsyncExitStack for this; in Go a loop is enough.
func (b *chatbot) close() {
	for _, session := range b.sessions {
		_ = session.Close()
	}
}
