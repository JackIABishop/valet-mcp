package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// drive feeds newline-delimited requests through a server and returns the
// decoded responses.
func drive(t *testing.T, s *Server, requests ...string) []map[string]any {
	t.Helper()

	var out strings.Builder
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("decode response %q: %v", line, err)
		}
		responses = append(responses, m)
	}
	return responses
}

func testServer(t *testing.T, tools ...Tool) *Server {
	t.Helper()
	s, err := NewServer("valet-test", "0.0.1", "test instructions", tools)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return s
}

func okTool(name, reply string) Tool {
	return Tool{
		Name:   name,
		Handle: func(context.Context, json.RawMessage) (string, error) { return reply, nil },
	}
}

// Notifications carry no id and must not be answered. Replying to one puts an
// unexpected message on the stream and desynchronises the client.
func TestNotificationsGetNoResponse(t *testing.T) {
	s := testServer(t, okTool("noop", "ok"))

	got := drive(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)

	if len(got) != 2 {
		t.Fatalf("got %d responses, want 2 — the notification should be silent", len(got))
	}
}

// A failing tool is a result the assistant can read and act on, not a transport
// error that kills the connection underneath it.
func TestToolFailureIsReturnedAsAResultNotAnError(t *testing.T) {
	failing := Tool{
		Name: "boom",
		Handle: func(context.Context, json.RawMessage) (string, error) {
			return "", errors.New("the database is unreachable")
		},
	}
	s := testServer(t, failing)

	got := drive(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"boom","arguments":{}}}`)

	if len(got) != 1 {
		t.Fatalf("got %d responses, want 1", len(got))
	}
	if _, isRPCError := got[0]["error"]; isRPCError {
		t.Fatal("a tool failure became a JSON-RPC error; it should be a tool result")
	}

	result, ok := got[0]["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing from %v", got[0])
	}
	if result["isError"] != true {
		t.Errorf("isError = %v, want true", result["isError"])
	}

	content := result["content"].([]any)[0].(map[string]any)
	if !strings.Contains(content["text"].(string), "database is unreachable") {
		t.Errorf("the failure reason was lost: %q", content["text"])
	}
}

// Malformed input must not stop the loop — the next request still gets served.
func TestMalformedRequestDoesNotStopTheServer(t *testing.T) {
	s := testServer(t, okTool("noop", "ok"))

	got := drive(t, s,
		`not json at all`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)

	if len(got) != 2 {
		t.Fatalf("got %d responses, want 2 (a parse error, then a served request)", len(got))
	}
	if got[0]["error"] == nil {
		t.Error("malformed JSON should produce a JSON-RPC error")
	}
	if got[1]["result"] == nil {
		t.Error("the request after malformed input should still be served")
	}
}

// A tool whose parameters are all optional must be callable with no arguments
// object at all, which is how clients often send it.
func TestToolCallWithoutArgumentsIsAccepted(t *testing.T) {
	var seen json.RawMessage
	probe := Tool{
		Name: "probe",
		Handle: func(_ context.Context, args json.RawMessage) (string, error) {
			seen = args
			var in struct {
				Category string `json:"category"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}
			return "category=" + in.Category, nil
		},
	}
	s := testServer(t, probe)

	got := drive(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"probe"}}`)

	result := got[0]["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("omitting arguments produced an error: %v", result)
	}
	if len(seen) != 0 && string(seen) != "null" {
		t.Errorf("arguments = %q, want empty", seen)
	}
}

func TestUnknownToolAndMethodAreDistinguishable(t *testing.T) {
	s := testServer(t, okTool("known", "ok"))

	got := drive(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"nonsense/method"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"missing","arguments":{}}}`,
	)

	for i, want := range []string{"unknown method", "unknown tool"} {
		rpcErr, ok := got[i]["error"].(map[string]any)
		if !ok {
			t.Fatalf("response %d has no error: %v", i, got[i])
		}
		if !strings.Contains(rpcErr["message"].(string), want) {
			t.Errorf("response %d message = %q, want it to mention %q", i, rpcErr["message"], want)
		}
	}
}

func TestInitializeNegotiatesImplementedProtocolVersion(t *testing.T) {
	s := testServer(t)

	got := drive(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)

	result := got[0]["result"].(map[string]any)
	if result["protocolVersion"] != protocolVersion {
		t.Errorf("protocolVersion = %v, want the implemented protocol version", result["protocolVersion"])
	}
	if result["instructions"] != "test instructions" {
		t.Error("instructions must be returned at initialize — they are the assistant's operating manual")
	}
}
