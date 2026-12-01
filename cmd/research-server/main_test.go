package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

const oneEntryFeed = `<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.00001v1</id>
    <published>2023-01-02T10:00:00Z</published>
    <title>Some Chemistry Paper</title>
    <summary>Some summary.</summary>
  </entry>
</feed>`

// connect starts the research server and a client joined by an in-memory
// transport. It does what the MCP Inspector does in the lesson, without a
// browser: the same handshake and the same requests.
func connect(t *testing.T, arxivStatus int) *mcp.ClientSession {
	t.Helper()
	arxiv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(arxivStatus)
		_, _ = w.Write([]byte(oneEntryFeed))
	}))
	t.Cleanup(arxiv.Close)

	store := papers.NewStore(t.TempDir())
	store.BaseURL = arxiv.URL

	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := newServer(store).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.1"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var parts []string
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestListTools(t *testing.T) {
	session := connect(t, http.StatusOK)

	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	required := map[string][]string{}
	for _, tool := range res.Tools {
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		required[tool.Name] = schema.Required
	}

	if got := strings.Join(required["search_papers"], ","); got != "topic" {
		t.Errorf("search_papers required = %q, want only topic", got)
	}
	if got := strings.Join(required["extract_info"], ","); got != "paper_id" {
		t.Errorf("extract_info required = %q, want paper_id", got)
	}
	if len(res.Tools) != 2 {
		t.Errorf("server lists %d tools, want 2", len(res.Tools))
	}
}

func TestCallTools(t *testing.T) {
	session := connect(t, http.StatusOK)
	ctx := context.Background()

	// The same two steps as in the Inspector: search, then look the ID up.
	search, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "search_papers",
		Arguments: map[string]any{"topic": "chemistry", "max_results": 1},
	})
	if err != nil {
		t.Fatalf("search_papers: %v", err)
	}
	if got := resultText(t, search); search.IsError || got != "2301.00001v1" {
		t.Fatalf("search_papers = %q (isError %v)", got, search.IsError)
	}

	tests := []struct {
		name    string
		paperID string
		want    string
	}{
		{name: "saved paper", paperID: "2301.00001v1", want: "Some Chemistry Paper"},
		{name: "unknown paper", paperID: "0000.00000", want: "no saved information"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name:      "extract_info",
				Arguments: map[string]any{"paper_id": tt.paperID},
			})
			if err != nil {
				t.Fatalf("extract_info: %v", err)
			}
			if got := resultText(t, res); res.IsError || !strings.Contains(got, tt.want) {
				t.Errorf("extract_info = %q (isError %v), want it to contain %q", got, res.IsError, tt.want)
			}
		})
	}
}

func TestToolFailureIsAnErrorResult(t *testing.T) {
	session := connect(t, http.StatusInternalServerError)

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "search_papers",
		Arguments: map[string]any{"topic": "chemistry"},
	})
	if err != nil {
		t.Fatalf("a failing tool must not break the protocol: %v", err)
	}
	if !res.IsError {
		t.Errorf("result is not marked as an error: %q", resultText(t, res))
	}
}

func TestMissingRequiredArgumentIsRejected(t *testing.T) {
	session := connect(t, http.StatusOK)

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "extract_info",
		Arguments: map[string]any{},
	})
	if err == nil && !res.IsError {
		t.Errorf("call without paper_id was accepted: %q", resultText(t, res))
	}
}
