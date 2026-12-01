package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sredxny/mcp-go-examples/internal/papers"
)

// A resource is read-only data that the server offers under a URI. The
// difference from a tool is who asks for it: a tool is called when the model
// decides to; a resource is read when the application (or its user) decides
// to. Here the chatbot reads one when the user types "@folders".
const (
	foldersURI = "papers://folders"
	// A template is a family of resources. {topic} is filled in by the
	// client: papers://physics, papers://chemistry and so on.
	topicURITemplate = "papers://{topic}"
	topicURIPrefix   = "papers://"

	summaryLimit = 500
)

// addResources registers the two resources of the lesson. Each call is one
// @mcp.resource("papers://...") decorator in Python.
func addResources(server *mcp.Server, store *papers.Store) {
	server.AddResource(&mcp.Resource{
		URI:         foldersURI,
		Name:        "folders",
		Description: "List the topics that have saved papers.",
		MIMEType:    "text/markdown",
	}, foldersResource(store))

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: topicURITemplate,
		Name:        "topic_papers",
		Description: "Details of every paper saved for one topic.",
		MIMEType:    "text/markdown",
	}, topicResource(store))
}

// foldersResource answers papers://folders with the list of topics.
func foldersResource(store *papers.Store) mcp.ResourceHandler {
	return func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		topics, err := store.Topics()
		if err != nil {
			return nil, err
		}

		var text strings.Builder
		text.WriteString("# Available Topics\n\n")
		if len(topics) == 0 {
			text.WriteString("No topics found. Search for papers first.\n")
		}
		for _, topic := range topics {
			fmt.Fprintf(&text, "- %s\n", topic)
		}
		if len(topics) > 0 {
			fmt.Fprintf(&text, "\nUse @%s to see the papers of that topic.\n", topics[0])
		}
		return markdownResult(req.Params.URI, text.String()), nil
	}
}

// topicResource answers papers://{topic} with the papers saved for that topic.
// As in the lesson, an unknown topic is answered with a short text that says
// so, not with a protocol error, so the user sees a readable message.
func topicResource(store *papers.Store) mcp.ResourceHandler {
	return func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		topic, err := url.PathUnescape(strings.TrimPrefix(uri, topicURIPrefix))
		if err != nil {
			return nil, fmt.Errorf("decode topic of %s: %w", uri, err)
		}

		saved, err := store.Papers(topic)
		if errors.Is(err, papers.ErrNoTopic) {
			text := fmt.Sprintf("# No papers found for topic: %s\n\nTry searching for papers on this topic first.\n", topic)
			return markdownResult(uri, text), nil
		}
		if err != nil {
			return nil, err
		}
		return markdownResult(uri, topicMarkdown(topic, saved)), nil
	}
}

// topicMarkdown writes the papers of a topic as a markdown document.
func topicMarkdown(topic string, saved map[string]papers.Info) string {
	// Sorted, so reading the same resource twice gives the same text.
	ids := make([]string, 0, len(saved))
	for id := range saved {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var text strings.Builder
	fmt.Fprintf(&text, "# Papers on %s\n\nTotal papers: %d\n\n", strings.ReplaceAll(topic, "_", " "), len(saved))
	for _, id := range ids {
		info := saved[id]
		fmt.Fprintf(&text, "## %s\n", info.Title)
		fmt.Fprintf(&text, "- **Paper ID**: %s\n", id)
		fmt.Fprintf(&text, "- **Authors**: %s\n", strings.Join(info.Authors, ", "))
		fmt.Fprintf(&text, "- **Published**: %s\n", info.Published)
		fmt.Fprintf(&text, "- **PDF URL**: [%s](%s)\n\n", info.PDFURL, info.PDFURL)
		fmt.Fprintf(&text, "### Summary\n%s\n\n---\n\n", shorten(info.Summary, summaryLimit))
	}
	return text.String()
}

// shorten cuts text to at most limit characters. It counts characters, not
// bytes, so it never cuts an accented letter in half.
func shorten(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "..."
}

func markdownResult(uri, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: text}},
	}
}
