package mcpserver

import (
	"cmp"
	"encoding/json"
	"errors"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akopichin/afm/pkg/server"
)

// Codes only in MCP; engine failures keep the code REST reports.
const (
	codeRunChanged = "run_changed"
	codeNotAllowed = "not_allowed"
	codeClosed     = "mcp_closed"
)

const codeInternal = "internal"

// Codes shared with REST, also the Kind of failures raised inside MCP.
const (
	codeInvalid  = "invalid"
	codeConflict = "conflict"
)

// The engine's kind of a command refused during shutdown.
const kindClosed = "closed"

type ToolError struct {
	Code    string     `json:"code"`
	Kind    string     `json:"kind"`
	Message string     `json:"message"`
	State   *postState `json:"state,omitempty"`
}

func (e *ToolError) Error() string { return e.Code + ": " + e.Message }

var errClosed = &ToolError{Code: codeClosed, Kind: kindClosed, Message: "the MCP service is shutting down"}

// Engine errors go through the REST classifier, so both transports name a failure the same way.
func toolError(err error) *ToolError {
	var te *ToolError
	if errors.As(err, &te) {
		return te
	}
	info := server.ClassifyEngineError(err)
	// As REST does; a closed engine is MCP's own code.
	code := cmp.Or(info.Code, info.Kind, codeInternal)
	if code == kindClosed {
		code = codeClosed
	}
	return &ToolError{Code: code, Kind: info.Kind, Message: info.Message}
}

func errorResult(err error) *sdkmcp.CallToolResult {
	te := toolError(err)
	res := &sdkmcp.CallToolResult{
		IsError:           true,
		StructuredContent: te,
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: te.Error()}},
	}
	return res
}

// The text block is for clients that read only text.
func okResult(v any) *sdkmcp.CallToolResult {
	raw, err := json.Marshal(v)
	if err != nil {
		return errorResult(err)
	}
	return &sdkmcp.CallToolResult{
		StructuredContent: json.RawMessage(raw),
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: string(raw)}},
	}
}
