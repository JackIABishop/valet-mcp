# Building an MCP server without an SDK

The Model Context Protocol sounds bigger than it is. For a server that only
exposes tools, it comes down to four JSON-RPC methods and two ways of moving
bytes. This is a tour of how Valet does it, in `internal/mcp`.

## The messages

MCP is [JSON-RPC 2.0](https://www.jsonrpc.org/specification). A request has an
`id` and a `method`; a notification has no `id` and never gets a reply.

```go
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}
```

`ID` stays a `json.RawMessage` because the specification lets it be a number
or a string, and the reply must echo it back exactly.

`HandleMessage` is the single entry point for both transports:

```go
func (s *Server) HandleMessage(ctx context.Context, raw []byte) (response, bool) {
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(nil, codeParseError, "malformed JSON"), true
	}
	if len(req.ID) == 0 {
		return response{}, false // a notification: never answered
	}
	return s.dispatch(ctx, req), true
}
```

Getting the notification rule wrong is the classic first bug. The client
sends `notifications/initialized` straight after the handshake, and answering
it puts an unexpected message on the stream.

## The four methods

**`initialize`** is the handshake. The client says which protocol revision it
speaks; the server answers with that revision if it supports it, otherwise
with the newest one it does, and the client decides whether to carry on. The
reply also declares capabilities (here only `tools`) and carries
`instructions`: text the client puts in front of the model before it calls
anything. Valet uses that for the owner's operating rules.

**`ping`** returns an empty object.

**`tools/list`** describes each tool: a name, a description, a JSON Schema for
its arguments, and optionally a title, annotations and an output schema. The
description is not documentation for people. It is the prompt the model reads
when deciding whether to call the tool, so Valet's descriptions carry
operating rules ("an item with on_cooldown true must not be recommended").

**`tools/call`** runs one. The important distinction is between two kinds of
failure:

- A **protocol error** (`{"error": …}`) means the request itself was wrong:
  an unknown tool, unreadable parameters.
- A **tool error** is a normal result with `isError: true`. The model sees it
  and can explain or retry.

```go
text, err := tool.Handle(ctx, params.Arguments)
if err != nil {
	return okResponse(req.ID, toolResult(err.Error(), true))
}
```

`"Black" matches several items — use item_id: …` belongs to the second
kind. Reported as a protocol error, the
model would only see that the connection failed.

## Annotations and structured output

Annotations are hints about a tool's behaviour: `readOnlyHint`,
`destructiveHint`, `idempotentHint` and `openWorldHint`. Clients use them to
decide what to auto-approve. Valet marks every `get_` tool read-only, and
marks `log_outfit` destructive but not idempotent: correcting an outfit
replaces its record, and adding one twice logs two outfits.

A tool that declares an `outputSchema` must return `structuredContent`
matching it. Valet's read tools already produced JSON text, so the server
parses that text and returns it in both forms:

```go
if tool.OutputSchema != nil {
	var structured map[string]any
	if err := json.Unmarshal([]byte(text), &structured); err != nil { … }
	result["structuredContent"] = structured
}
```

The trap is `null`: a Go nil slice encodes as `null`, which fails a schema
that says `array`. The tools initialise empty slices, and a test checks every
structured tool against its schema on an empty database and a full one.

## Transport 1: stdio

The client starts the server as a child process and exchanges one JSON
message per line on stdin and stdout.

```go
scanner := bufio.NewScanner(r)
scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
for scanner.Scan() {
	resp, wantsReply := s.HandleMessage(ctx, scanner.Bytes())
	if wantsReply {
		encoder.Encode(resp)
	}
}
```

Two details matter. The default 64 KB line limit is too small once a message
carries a whole style brief, so the buffer is raised. And **stdout belongs to
the protocol**: a stray `fmt.Println` corrupts the stream, so every log line
goes to stderr.

## Transport 2: Streamable HTTP

The client POSTs each message to one endpoint and gets the reply as the
response body. The specification also allows streaming replies over
server-sent events and a GET for server-initiated messages. Valet uses
neither, so a GET gets a 405 with an explanation rather than a hanging
connection.

The rules that matter for a server on the open internet:

- **Validate `Origin`.** A browser page on another site could otherwise drive
  a server on your machine or network (DNS rebinding). Requests without an
  Origin header do not come from a browser and are allowed.
- **Check `MCP-Protocol-Version`.** After the handshake the client sends the
  negotiated revision on every request. A version the server does not speak
  is a 400.
- **Authenticate before anything else**, and answer failure with the same 404
  as a missing page.

All of this lives in `http.go`. The JSON-RPC handling is the same
`HandleMessage` the stdio loop calls.

## Testing it against a real client

Unit tests prove the server does what its author thinks the protocol says.
The [MCP Inspector](https://github.com/modelcontextprotocol/inspector) CLI
proves a real client agrees. It is built on the reference TypeScript SDK,
which validates `structuredContent` against the declared schemas.
`scripts/conformance.sh` drives the built binary through it over both
transports, and CI runs it on every push.

```bash
npx @modelcontextprotocol/inspector --cli ./valet --db demo.db --method tools/list
```
