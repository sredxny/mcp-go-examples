package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

const oneEntryFeed = `<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2301.00001v1</id>
    <published>2023-01-02T10:00:00Z</published>
    <title>Some Paper</title>
    <summary>Some summary.</summary>
  </entry>
</feed>`

func TestExecuteTool(t *testing.T) {
	tests := []struct {
		name    string
		feed    string
		tool    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "search returns ids", feed: oneEntryFeed, tool: "search_papers", input: `{"topic":"physics"}`, want: "2301.00001v1"},
		{name: "search with no results", feed: `<feed xmlns="http://www.w3.org/2005/Atom"></feed>`, tool: "search_papers", input: `{"topic":"physics","max_results":2}`, want: "didn't return any results"},
		{name: "extract unknown paper", tool: "extract_info", input: `{"paper_id":"0000.00000"}`, want: "no saved information"},
		{name: "wrong input type", tool: "search_papers", input: `{"topic":7}`, wantErr: true},
		{name: "unknown tool", tool: "delete_papers", input: `{}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.feed))
			}))
			defer srv.Close()
			store := papers.NewStore(t.TempDir())
			store.BaseURL = srv.URL

			got, err := executeTool(context.Background(), store, tt.tool, json.RawMessage(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("result = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestToolSchemasNames(t *testing.T) {
	var names []string
	for _, tool := range toolSchemas() {
		names = append(names, tool.OfTool.Name)
	}
	if got := strings.Join(names, ","); got != "search_papers,extract_info" {
		t.Errorf("tool names = %s", got)
	}
}
