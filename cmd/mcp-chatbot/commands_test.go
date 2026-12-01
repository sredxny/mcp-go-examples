package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// featureSession joins a client to an in-memory server that has one fixed
// resource, one templated resource and one prompt, all under the given scheme.
func featureSession(t *testing.T, scheme, promptName string) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: scheme, Version: "v0.0.1"}, nil)

	echoURI := func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: req.Params.URI, Text: "content of " + req.Params.URI},
		}}, nil
	}
	server.AddResource(&mcp.Resource{URI: scheme + "://folders", Name: "folders"}, echoURI)
	server.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: scheme + "://{topic}", Name: "topic"}, echoURI)

	server.AddPrompt(&mcp.Prompt{
		Name:        promptName,
		Description: "A test prompt.",
		Arguments: []*mcp.PromptArgument{
			{Name: "topic", Description: "What to look for", Required: true},
			{Name: "count", Description: "How many"},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		if req.Params.Arguments["topic"] == "fail" {
			return nil, errors.New("the prompt failed")
		}
		text := "find " + req.Params.Arguments["count"] + " about " + req.Params.Arguments["topic"]
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: text}},
		}}, nil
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

// botWithFeatures has a "papers" server with resources and a prompt, and a
// tools-only server, like the filesystem server, that has neither.
func botWithFeatures(t *testing.T) *chatbot {
	t.Helper()
	ctx := context.Background()
	bot := newTestBot()
	if err := bot.addSession(ctx, "papers", featureSession(t, "papers", "search_prompt")); err != nil {
		t.Fatal(err)
	}
	if err := bot.addSession(ctx, "files", fakeSession(t, "files", "read_file")); err != nil {
		t.Fatal(err)
	}
	return bot
}

func TestAddSessionRecordsPromptsAndResources(t *testing.T) {
	bot := botWithFeatures(t)

	if len(bot.sessions) != 2 {
		t.Errorf("sessions = %d, want 2 (a server without prompts or resources still connects)", len(bot.sessions))
	}
	if len(bot.prompts) != 1 || bot.promptSession["search_prompt"] == nil {
		t.Errorf("prompts = %d, want search_prompt recorded", len(bot.prompts))
	}
	if bot.resourceSession["papers://folders"] == nil {
		t.Error("papers://folders was not recorded")
	}
	if len(bot.templates) != 1 || bot.templates[0].prefix != "papers://" {
		t.Errorf("templates = %+v, want one with prefix papers://", bot.templates)
	}
}

func TestResourceText(t *testing.T) {
	bot := botWithFeatures(t)

	tests := []struct {
		name    string
		uri     string
		want    string
		wantErr bool
	}{
		{name: "fixed resource", uri: "papers://folders", want: "content of papers://folders"},
		{name: "templated resource", uri: "papers://physics", want: "content of papers://physics"},
		{name: "scheme no server has", uri: "books://physics", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bot.resourceText(context.Background(), tt.uri)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("resourceText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPromptText(t *testing.T) {
	bot := botWithFeatures(t)

	tests := []struct {
		name    string
		prompt  string
		args    map[string]string
		want    string
		wantErr bool
	}{
		{name: "prompt with arguments", prompt: "search_prompt", args: map[string]string{"topic": "math", "count": "3"}, want: "find 3 about math"},
		{name: "unknown prompt", prompt: "nope", wantErr: true},
		{name: "missing required argument", prompt: "search_prompt", args: map[string]string{"count": "3"}, wantErr: true},
		{name: "server rejects the prompt", prompt: "search_prompt", args: map[string]string{"topic": "fail"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bot.promptText(context.Background(), tt.prompt, tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("promptText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPromptList(t *testing.T) {
	got := botWithFeatures(t).promptList()
	for _, want := range []string{"search_prompt: A test prompt.", "topic (required): What to look for", "count (optional): How many"} {
		if !strings.Contains(got, want) {
			t.Errorf("promptList = %q, want it to contain %q", got, want)
		}
	}

	if got := newTestBot().promptList(); !strings.Contains(got, "No prompts available") {
		t.Errorf("promptList with no prompts = %q", got)
	}
}

func TestParsePromptCommand(t *testing.T) {
	tests := []struct {
		name     string
		rest     string
		wantName string
		wantArgs map[string]string
		wantErr  bool
	}{
		{name: "name only", rest: " generate", wantName: "generate", wantArgs: map[string]string{}},
		{name: "one argument", rest: " generate topic=math", wantName: "generate", wantArgs: map[string]string{"topic": "math"}},
		{name: "two arguments", rest: " generate topic=math num_papers=3", wantName: "generate", wantArgs: map[string]string{"topic": "math", "num_papers": "3"}},
		{name: "value with spaces", rest: " generate topic=machine learning num_papers=3", wantName: "generate", wantArgs: map[string]string{"topic": "machine learning", "num_papers": "3"}},
		{name: "value containing an equals sign", rest: " fetch url=https://example.com/?a=b", wantName: "fetch", wantArgs: map[string]string{"url": "https://example.com/?a=b"}},
		{name: "nothing after the command", rest: "  ", wantErr: true},
		{name: "argument without a name", rest: " generate math", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, args, err := parsePromptCommand(tt.rest)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if name != tt.wantName || !reflect.DeepEqual(args, tt.wantArgs) {
				t.Errorf("got %q %v, want %q %v", name, args, tt.wantName, tt.wantArgs)
			}
		})
	}
}

// These inputs are handled without calling the model, so they can be tested.
func TestHandleInputWithoutTheModel(t *testing.T) {
	bot := botWithFeatures(t)

	tests := []struct {
		name    string
		line    string
		wantErr bool
	}{
		{name: "fixed resource", line: "@folders"},
		{name: "topic resource", line: "@quantum physics"},
		{name: "prompt list", line: "/prompts"},
		{name: "unknown command", line: "/help", wantErr: true},
		{name: "prompt command without a name", line: "/prompt", wantErr: true},
		{name: "unknown prompt", line: "/prompt nope topic=math", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := bot.handleInput(context.Background(), tt.line); (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
