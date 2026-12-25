package mcp

import (
	"context"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Enforce the advertised schema here. Otherwise a misspelled or unsupported
// filter can silently turn a narrow question into a citywide result.
func addReadTool(s *server.MCPServer, tool mcp.Tool, run server.ToolHandlerFunc) {
	mcp.WithReadOnlyHintAnnotation(true)(&tool)
	mcp.WithDestructiveHintAnnotation(false)(&tool)
	mcp.WithSchemaAdditionalProperties(false)(&tool)
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		panic(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		panic(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		panic(err)
	}
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetRawArguments()
		if args == nil {
			args = map[string]any{}
		}
		if err := resolved.Validate(args); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return run(ctx, req)
	})
}
