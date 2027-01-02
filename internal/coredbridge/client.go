package coredbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	_ CoredBridge = (*CLIBridge)(nil)
	_ CoredBridge = (*MCPBridge)(nil)
)

// CLIBridge and MCPBridge use the same remote catalog, including its schemas.
// No tool arguments are evaluated as a command, URI or credential.
type CLIBridge struct {
	Session   *mcp.ClientSession
	Output    io.Writer
	Tool      string
	Arguments json.RawMessage
}

func (*CLIBridge) Name() string { return "CLIBridge" }
func (b *CLIBridge) Run(ctx context.Context) error {
	if b.Tool == "" {
		var tools []*mcp.Tool
		for t, err := range b.Session.Tools(ctx, nil) {
			if err != nil {
				return err
			}
			tools = append(tools, t)
		}
		return json.NewEncoder(b.Output).Encode(tools)
	}
	result, err := b.Session.CallTool(ctx, &mcp.CallToolParams{Name: b.Tool, Arguments: b.Arguments})
	if err != nil {
		return err
	}
	if result.IsError {
		if len(result.Content) > 0 {
			if msg, ok := result.Content[0].(*mcp.TextContent); ok {
				return errors.New(msg.Text)
			}
		}
		return errors.New("tool execution failed")
	}
	if len(result.Content) == 1 {
		if msg, ok := result.Content[0].(*mcp.TextContent); ok && json.Valid([]byte(msg.Text)) {
			_, err = fmt.Fprintln(b.Output, msg.Text)
			return err
		}
	}
	return json.NewEncoder(b.Output).Encode(result)
}

// MCPBridge exposes cored tools to a local stdio MCP client. Credentials stay
// with the outgoing HTTP client. Only declared tools are forwarded.
type MCPBridge struct {
	Session   *mcp.ClientSession
	Transport mcp.Transport
}

func (*MCPBridge) Name() string { return "MCPBridge" }
func (b *MCPBridge) Run(ctx context.Context) error {
	s := mcp.NewServer(&mcp.Implementation{Name: "CoredBridge", Version: "1"}, nil)
	for t, err := range b.Session.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		s.AddTool(t, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return b.Session.CallTool(ctx, &mcp.CallToolParams{Name: t.Name, Arguments: req.Params.Arguments})
		})
	}
	return s.Run(ctx, b.Transport)
}
