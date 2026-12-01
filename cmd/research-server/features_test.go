package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readResource(t *testing.T, session *mcp.ClientSession, uri string) string {
	t.Helper()
	res, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("ReadResource %s: %v", uri, err)
	}
	if len(res.Contents) != 1 {
		t.Fatalf("ReadResource %s returned %d contents, want 1", uri, len(res.Contents))
	}
	return res.Contents[0].Text
}

func TestServerListsResourcesAndPrompts(t *testing.T) {
	session := connect(t, http.StatusOK)
	ctx := context.Background()

	resources, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if len(resources.Resources) != 1 || resources.Resources[0].URI != "papers://folders" {
		t.Errorf("resources = %+v, want only papers://folders", resources.Resources)
	}

	templates, err := session.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates: %v", err)
	}
	if len(templates.ResourceTemplates) != 1 || templates.ResourceTemplates[0].URITemplate != "papers://{topic}" {
		t.Errorf("templates = %+v, want only papers://{topic}", templates.ResourceTemplates)
	}

	prompts, err := session.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	if len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "generate_search_prompt" {
		t.Fatalf("prompts = %+v, want only generate_search_prompt", prompts.Prompts)
	}
	required := map[string]bool{}
	for _, arg := range prompts.Prompts[0].Arguments {
		required[arg.Name] = arg.Required
	}
	if !required["topic"] || required["num_papers"] || len(required) != 2 {
		t.Errorf("prompt arguments (name: required) = %v, want topic required and num_papers optional", required)
	}
}

func TestResources(t *testing.T) {
	session := connect(t, http.StatusOK)

	if got := readResource(t, session, "papers://folders"); !strings.Contains(got, "No topics found") {
		t.Errorf("folders before any search = %q", got)
	}

	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "search_papers",
		Arguments: map[string]any{"topic": "Organic Chemistry"},
	})
	if err != nil {
		t.Fatalf("search_papers: %v", err)
	}

	tests := []struct {
		name string
		uri  string
		want []string
	}{
		{name: "folders", uri: "papers://folders", want: []string{"- organic_chemistry", "@organic_chemistry"}},
		{name: "topic", uri: "papers://organic_chemistry", want: []string{"# Papers on organic chemistry", "Total papers: 1", "## Some Chemistry Paper", "**Paper ID**: 2301.00001v1"}},
		{name: "topic with an encoded space", uri: "papers://Organic%20Chemistry", want: []string{"Total papers: 1"}},
		{name: "unknown topic", uri: "papers://biology", want: []string{"# No papers found for topic: biology"}},
		{name: "path outside the papers folder", uri: "papers://..%2F..", want: []string{"# No papers found"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := readResource(t, session, tt.uri)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("%s = %q, want it to contain %q", tt.uri, got, want)
				}
			}
		})
	}
}

func TestSearchPrompt(t *testing.T) {
	session := connect(t, http.StatusOK)

	tests := []struct {
		name    string
		args    map[string]string
		want    []string
		wantErr bool
	}{
		{name: "default number of papers", args: map[string]string{"topic": "math"}, want: []string{`Find 5 academic papers about "math"`, "max_results 5"}},
		{name: "given number of papers", args: map[string]string{"topic": "math", "num_papers": "2"}, want: []string{`Find 2 academic papers`, "max_results 2"}},
		{name: "missing topic", args: map[string]string{"num_papers": "2"}, wantErr: true},
		{name: "number is not a number", args: map[string]string{"topic": "math", "num_papers": "many"}, wantErr: true},
		{name: "number is zero", args: map[string]string{"topic": "math", "num_papers": "0"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := session.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "generate_search_prompt", Arguments: tt.args})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			text, ok := res.Messages[0].Content.(*mcp.TextContent)
			if len(res.Messages) != 1 || !ok || res.Messages[0].Role != "user" {
				t.Fatalf("messages = %+v, want one user text message", res.Messages)
			}
			for _, want := range tt.want {
				if !strings.Contains(text.Text, want) {
					t.Errorf("prompt = %q, want it to contain %q", text.Text, want)
				}
			}
		})
	}
}

func TestShorten(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		limit int
		want  string
	}{
		{name: "short text is kept", text: "abc", limit: 5, want: "abc"},
		{name: "exact length is kept", text: "abcde", limit: 5, want: "abcde"},
		{name: "long text is cut", text: "abcdef", limit: 5, want: "abcde..."},
		{name: "accented letters stay whole", text: "ñññ", limit: 2, want: "ññ..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shorten(tt.text, tt.limit); got != tt.want {
				t.Errorf("shorten = %q, want %q", got, tt.want)
			}
		})
	}
}
