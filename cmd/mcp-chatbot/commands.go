package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The three kinds of things an MCP server offers differ in who decides to
// use them:
//
//   - a tool is chosen by the model, in the middle of answering;
//   - a resource is read by the application; here, when the user types "@...";
//   - a prompt is picked by the user; here, with "/prompt ...".
//
// So tools go through processQuery, and this file holds the other two, which
// the chatbot handles before the model is involved at all.

// papersScheme is how this chatbot turns "@physics" into a resource URI. The
// "@" shortcut is a choice of this user interface, not part of MCP.
const papersScheme = "papers://"

// handleInput decides what one line typed by the user is.
func (b *chatbot) handleInput(ctx context.Context, line string) error {
	switch {
	case strings.HasPrefix(line, "@"):
		// "@folders" reads papers://folders, "@physics" reads papers://physics.
		topic := strings.TrimSpace(strings.TrimPrefix(line, "@"))
		text, err := b.resourceText(ctx, papersScheme+url.PathEscape(topic))
		if err != nil {
			return err
		}
		fmt.Println("\n" + text)
		return nil

	case line == "/prompts":
		fmt.Print(b.promptList())
		return nil

	case line == "/prompt" || strings.HasPrefix(line, "/prompt "):
		name, args, err := parsePromptCommand(strings.TrimPrefix(line, "/prompt"))
		if err != nil {
			return err
		}
		text, err := b.promptText(ctx, name, args)
		if err != nil {
			return err
		}
		// The filled-in prompt is sent to the model as if the user typed it.
		fmt.Printf("\nExecuting prompt %s...\n", name)
		return b.processQuery(ctx, text)

	case strings.HasPrefix(line, "/"):
		return fmt.Errorf("unknown command %q: use /prompts or /prompt <name> <arg=value>", line)

	default:
		return b.processQuery(ctx, line)
	}
}

// resourceText is get_resource: read one resource and return its text.
func (b *chatbot) resourceText(ctx context.Context, uri string) (string, error) {
	session := b.sessionForResource(uri)
	if session == nil {
		return "", fmt.Errorf("no server offers the resource %s", uri)
	}

	res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return "", fmt.Errorf("read resource %s: %w", uri, err)
	}
	var parts []string
	for _, content := range res.Contents {
		parts = append(parts, content.Text)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("resource %s is empty", uri)
	}
	return strings.Join(parts, "\n"), nil
}

// sessionForResource finds the server that owns a URI. A fixed resource such
// as papers://folders is matched exactly. Anything else is matched against
// the templates: papers://physics belongs to the server of papers://{topic}.
func (b *chatbot) sessionForResource(uri string) *mcp.ClientSession {
	if session, ok := b.resourceSession[uri]; ok {
		return session
	}
	for _, template := range b.templates {
		if strings.HasPrefix(uri, template.prefix) {
			return template.session
		}
	}
	return nil
}

// promptList is list_prompts: the prompts of every server and their arguments.
func (b *chatbot) promptList() string {
	if len(b.prompts) == 0 {
		return "No prompts available.\n"
	}

	var text strings.Builder
	text.WriteString("\nAvailable prompts:\n")
	for _, prompt := range b.prompts {
		fmt.Fprintf(&text, "- %s: %s\n", prompt.Name, prompt.Description)
		for _, arg := range prompt.Arguments {
			need := "optional"
			if arg.Required {
				need = "required"
			}
			fmt.Fprintf(&text, "    %s (%s): %s\n", arg.Name, need, arg.Description)
		}
	}
	text.WriteString("\nUse: /prompt <name> <arg=value> ...\n")
	return text.String()
}

// promptText is the first half of execute_prompt: ask the server that owns
// the prompt for its text with the arguments filled in (prompts/get).
func (b *chatbot) promptText(ctx context.Context, name string, args map[string]string) (string, error) {
	session, ok := b.promptSession[name]
	if !ok {
		return "", fmt.Errorf("no server offers a prompt named %q: type /prompts to list them", name)
	}

	res, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: name, Arguments: args})
	if err != nil {
		return "", fmt.Errorf("get prompt %s: %w", name, err)
	}
	var parts []string
	for _, message := range res.Messages {
		if text, ok := message.Content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("prompt %s returned no text", name)
	}
	return strings.Join(parts, "\n"), nil
}

// parsePromptCommand reads what follows "/prompt": a prompt name, then
// arg=value pairs. A word without "=" continues the value before it, so
// "topic=machine learning num_papers=3" gives topic "machine learning".
func parsePromptCommand(rest string) (string, map[string]string, error) {
	words := strings.Fields(rest)
	if len(words) == 0 {
		return "", nil, fmt.Errorf("usage: /prompt <name> <arg=value> ...")
	}

	name, args := words[0], map[string]string{}
	last := ""
	for _, word := range words[1:] {
		if key, value, ok := strings.Cut(word, "="); ok && key != "" {
			args[key] = value
			last = key
			continue
		}
		if last == "" {
			return "", nil, fmt.Errorf("argument %q must be written as name=value", word)
		}
		args[last] += " " + word
	}
	return name, args, nil
}
