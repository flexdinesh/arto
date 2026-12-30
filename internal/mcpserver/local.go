package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/media"
)

const localInstructions = artifactFormats + `
This library belongs to the local installation owner. Draft and published artifacts both have desktop links. Local artifacts are always private; omit visibility. Report the artifact ID and desktop link.
Read get_artifact_guide (or arto://guide) and list_personas (or arto://personas) before writing. For embedded images, call upload_image with base64 and alt text and paste its Markdown snippet. For a standalone image, use format "image" with file and alt_text. Use check_artifact before creating or editing a Markdown document or Mermaid diagram. To create, call create_artifact with the persona handle and format. To edit, call get_artifact, then update_artifact with the version as expected_version and an edit_note.`

// RegisterLocal mounts the two sources on the private agent router. This
// handler must only be reached over the owner-checked local Unix listener.
func RegisterLocal(mux *http.ServeMux, ops *agentops.Service, version string, logger *slog.Logger) {
	for _, source := range []string{"cli", "mcp"} {
		resolve := func(ctx context.Context, _ *mcp.RequestExtra) (agentops.Caller, error) {
			user, ok := authn.User(ctx)
			m, teamOK := authn.Team(ctx)
			if !ok || user.ID == "" || !teamOK {
				return agentops.Caller{}, agentops.ErrMissingOwner
			}
			return agentops.Caller{UserID: user.ID, TeamID: m.Team.ID, Via: source}, nil
		}
		server := newServer(ops, version, localInstructions, logger, resolve, true)
		handler := streamable(server, logger, ops.MaxImageBytes())
		mux.HandleFunc("/"+source, func(w http.ResponseWriter, r *http.Request) {
			if _, err := resolve(r.Context(), nil); err != nil {
				http.Error(w, "local installation owner unavailable; inspect arto service status", http.StatusServiceUnavailable)
				return
			}
			handler.ServeHTTP(w, r)
		})
	}
}

// AgentClient calls Arto's agent tools over the supplied HTTP transport.
type AgentClient struct {
	session *mcp.ClientSession
}

func ConnectLocal(ctx context.Context, httpClient *http.Client, endpoint, version string) (*AgentClient, error) {
	client, err := connectAgent(ctx, httpClient, endpoint, version, 0)
	if err != nil {
		return nil, fmt.Errorf("connect to local agent service: %w; inspect arto service status", err)
	}
	return client, nil
}

func ConnectHosted(ctx context.Context, httpClient *http.Client, endpoint, version string) (*AgentClient, error) {
	return connectAgent(ctx, httpClient, endpoint, version, -1)
}

func connectAgent(ctx context.Context, httpClient *http.Client, endpoint, version string, retries int) (*AgentClient, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "arto", Version: version}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: retries,
	}, nil)
	if err != nil {
		return nil, err
	}
	return &AgentClient{session: session}, nil
}

func (c *AgentClient) Close() error { return c.session.Close() }

// Call returns the shared structured result, or the guide's Markdown text.
func (c *AgentClient) Call(ctx context.Context, name string, input any) (any, error) {
	result, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		return nil, err
	}
	if result.IsError {
		var messages []string
		for _, content := range result.Content {
			if text, ok := content.(*mcp.TextContent); ok && text.Text != "" {
				messages = append(messages, text.Text)
			}
		}
		if len(messages) == 0 {
			return nil, errors.New("agent operation failed")
		}
		return nil, errors.New(strings.Join(messages, "\n"))
	}
	if name == "get_artifact_guide" && len(result.Content) == 1 {
		if content, ok := result.Content[0].(*mcp.TextContent); ok {
			return content.Text, nil
		}
	}
	if result.StructuredContent == nil {
		return nil, errors.New("agent service returned no result")
	}
	return result.StructuredContent, nil
}

// RunStdio mirrors the local service's tool schemas and resource catalog. The
// service validates arguments and performs all operations, including writes.
func (c *AgentClient) RunStdio(ctx context.Context, logger *slog.Logger) error {
	init := c.session.InitializeResult()
	server := mcp.NewServer(init.ServerInfo, &mcp.ServerOptions{
		Instructions: init.Instructions, Logger: sdkLogger(logger),
	})
	server.AddReceivingMiddleware(legacyToolNames, fileToolGuards)
	for tool, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list local tools: %w", err)
		}
		server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result, err := c.session.CallTool(ctx, &mcp.CallToolParams{
				Name: req.Params.Name, Arguments: req.Params.Arguments,
			})
			if err != nil {
				result = &mcp.CallToolResult{}
				result.SetError(fmt.Errorf("call local service: %w", err))
			}
			return result, nil
		})
	}
	for resource, err := range c.session.Resources(ctx, nil) {
		if err != nil {
			return fmt.Errorf("list local resources: %w", err)
		}
		server.AddResource(resource, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return c.session.ReadResource(ctx, &mcp.ReadResourceParams{URI: req.Params.URI})
		})
	}
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: int(maxRequestBodyBytes(media.DefaultMaxBytes))})
}
