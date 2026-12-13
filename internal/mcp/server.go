// Package mcp implements the Model Context Protocol server that Claude talks
// to.
//
// The protocol is JSON-RPC 2.0, and it is implemented directly here rather than
// through an SDK. The message set Valet needs is small — initialize, ping,
// tools/list, tools/call — and writing it out keeps the dependency surface at
// zero for a server whose whole job is to be reliable first thing every
// morning. docs/building-an-mcp-server.md walks through it.
//
// Transport is a detail: Serve takes an io.Reader and io.Writer, so stdio today
// and HTTP later run the identical tool layer. A tool that behaves differently
// depending on transport is a bug.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// supportedVersions are the protocol revisions Valet speaks, newest first.
//
// Negotiation follows the specification: a client asking for one of these
// gets it back; a client asking for anything else gets the newest, and
// decides for itself whether it can carry on. Echoing an unknown version back
// would claim support for a protocol nobody here has read.
var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// LatestProtocolVersion is the newest revision Valet implements.
func LatestProtocolVersion() string { return supportedVersions[0] }

// SupportsVersion reports whether v is a revision Valet implements.
func SupportsVersion(v string) bool {
	for _, s := range supportedVersions {
		if v == s {
			return true
		}
	}
	return false
}

// JSON-RPC error codes from the specification.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server dispatches MCP requests to a set of registered tools.
type Server struct {
	name         string
	version      string
	instructions string
	tools        []Tool
	byName       map[string]Tool
}

// Tool is one callable the assistant can invoke.
//
// Description is not documentation — it is the instruction the assistant reads
// when deciding whether to call this tool, so it carries the operating rules
// that matter at the point of decision.
type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema map[string]any

	// OutputSchema, when set, declares the shape of the tool's JSON result.
	// The result is then also returned as structuredContent, so a client can
	// use it without parsing text.
	OutputSchema map[string]any

	Annotations Annotations
	Handle      func(ctx context.Context, args json.RawMessage) (string, error)
}

// Annotations are hints a client uses to decide how carefully to treat a
// tool: whether to ask before calling it, whether a retry is safe. They are
// hints, not guarantees, and a client should not trust them from a server it
// does not trust — which is why they describe behaviour honestly rather than
// optimistically.
type Annotations struct {
	ReadOnly    bool // changes nothing
	Destructive bool // may overwrite or remove what is already there
	Idempotent  bool // calling twice with the same arguments does no more than once
}

func (a Annotations) wire(title string) map[string]any {
	out := map[string]any{
		"readOnlyHint":  a.ReadOnly,
		"openWorldHint": false, // every tool works on the local database only
	}
	if title != "" {
		out["title"] = title
	}
	if !a.ReadOnly {
		out["destructiveHint"] = a.Destructive
		out["idempotentHint"] = a.Idempotent
	}
	return out
}

// NewServer builds a server. Instructions are returned at initialize and sit in
// front of the assistant before it calls anything.
func NewServer(name, version, instructions string, tools []Tool) (*Server, error) {
	byName := make(map[string]Tool, len(tools))
	for _, t := range tools {
		if t.Name == "" {
			return nil, errors.New("register tool: empty name")
		}
		if _, dup := byName[t.Name]; dup {
			return nil, fmt.Errorf("register tool %q: already registered", t.Name)
		}
		byName[t.Name] = t
	}

	return &Server{
		name:         name,
		version:      version,
		instructions: instructions,
		tools:        tools,
		byName:       byName,
	}, nil
}

// Serve reads newline-delimited JSON-RPC messages until the reader closes.
//
// A malformed or failing request never stops the loop: the assistant gets an
// error it can act on, and the morning continues.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Tool results carry the whole style brief, so the default 64KB line limit
	// is not enough headroom for incoming messages either.
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	encoder := json.NewEncoder(w)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		resp, wantsReply := s.HandleMessage(ctx, line)
		if !wantsReply {
			continue
		}
		if err := encoder.Encode(resp); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	return nil
}

// HandleMessage processes one JSON-RPC message and reports whether a reply is
// due. Notifications carry no id and take no response.
//
// Both transports go through here, which is what makes "a tool that behaves
// differently over HTTP than over stdio is a bug" true by construction rather
// than by discipline.
func (s *Server) HandleMessage(ctx context.Context, raw []byte) (response, bool) {
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(nil, codeParseError, "malformed JSON"), true
	}
	if len(req.ID) == 0 {
		return response{}, false
	}
	return s.dispatch(ctx, req), true
}

func (s *Server) dispatch(ctx context.Context, req request) response {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "tools/list":
		return okResponse(req.ID, map[string]any{"tools": s.toolDescriptors()})
	case "tools/call":
		return s.handleToolCall(ctx, req)
	case "ping":
		return okResponse(req.ID, map[string]any{})
	default:
		return errorResponse(req.ID, codeMethodNotFound, "unknown method: "+req.Method)
	}
}

func (s *Server) handleInitialize(req request) response {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	// Params are optional here; an unparseable body still gets a usable session.
	_ = json.Unmarshal(req.Params, &params)

	version := params.ProtocolVersion
	if !SupportsVersion(version) {
		version = LatestProtocolVersion()
	}

	return okResponse(req.ID, map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]any{
			"name":    s.name,
			"version": s.version,
		},
		"instructions": s.instructions,
	})
}

func (s *Server) handleToolCall(ctx context.Context, req request) response {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "could not read tool call parameters")
	}

	// The specification answers an unknown tool with invalid params: the
	// method, tools/call, exists; the argument naming the tool is wrong.
	tool, ok := s.byName[params.Name]
	if !ok {
		return errorResponse(req.ID, codeInvalidParams, "unknown tool: "+params.Name)
	}

	text, err := tool.Handle(ctx, params.Arguments)
	if err != nil {
		// Tool failures are results, not transport errors: the assistant should
		// see what went wrong and be able to explain or retry, rather than
		// having the connection fail underneath it.
		return okResponse(req.ID, toolResult(err.Error(), true))
	}

	result := toolResult(text, false)
	if tool.OutputSchema != nil {
		// Text stays for clients that predate structured output; the same
		// JSON goes alongside it for those that use it.
		var structured map[string]any
		if err := json.Unmarshal([]byte(text), &structured); err != nil {
			return errorResponse(req.ID, codeInternalError, "tool "+tool.Name+" declared an output schema but returned non-JSON")
		}
		result["structuredContent"] = structured
	}
	return okResponse(req.ID, result)
}

func (s *Server) toolDescriptors() []map[string]any {
	out := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		d := map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
			"annotations": t.Annotations.wire(t.Title),
		}
		if t.Title != "" {
			d["title"] = t.Title
		}
		if t.OutputSchema != nil {
			d["outputSchema"] = t.OutputSchema
		}
		out = append(out, d)
	}
	return out
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func okResponse(id json.RawMessage, result any) response {
	return response{JSONRPC: "2.0", ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string) response {
	if id == nil {
		id = json.RawMessage("null")
	}
	return response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}}
}
