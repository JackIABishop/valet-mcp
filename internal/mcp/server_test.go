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

	for i, want := range []struct {
		text string
		code float64
	}{{"unknown method", codeMethodNotFound}, {"unknown tool", codeInvalidParams}} {
		rpcErr, ok := got[i]["error"].(map[string]any)
		if !ok {
			t.Fatalf("response %d has no error: %v", i, got[i])
		}
		if !strings.Contains(rpcErr["message"].(string), want.text) || rpcErr["code"] != want.code {
			t.Errorf("response %d = %v, want code %v mentioning %q", i, rpcErr, want.code, want.text)
		}
	}
}

func TestInitializeNegotiatesTheProtocolVersion(t *testing.T) {
	s := testServer(t)

	got := drive(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{}}`,
	)

	cases := []struct{ got, want, why string }{
		{versionOf(got[0]), "2024-11-05", "a supported older version is honoured"},
		{versionOf(got[1]), LatestProtocolVersion(), "an unknown version gets the newest Valet speaks, not an echo"},
		{versionOf(got[2]), LatestProtocolVersion(), "no version gets the newest"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("protocolVersion = %q, want %q: %s", c.got, c.want, c.why)
		}
	}

	if got[0]["result"].(map[string]any)["instructions"] != "test instructions" {
		t.Error("instructions must be returned at initialize — they are the assistant's operating manual")
	}
}

func versionOf(resp map[string]any) string {
	v, _ := resp["result"].(map[string]any)["protocolVersion"].(string)
	return v
}

func TestToolsListCarriesAnnotationsAndOutputSchema(t *testing.T) {
	reader := okTool("read_it", `{"n": 1}`)
	reader.Title = "Read it"
	reader.Annotations = Annotations{ReadOnly: true}
	reader.OutputSchema = map[string]any{"type": "object"}
	writer := okTool("write_it", "done")
	writer.Annotations = Annotations{Idempotent: true}

	got := drive(t, testServer(t, reader, writer),
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_it"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"write_it"}}`,
	)

	tools := got[0]["result"].(map[string]any)["tools"].([]any)
	read := tools[0].(map[string]any)
	write := tools[1].(map[string]any)

	ra := read["annotations"].(map[string]any)
	if ra["readOnlyHint"] != true || ra["title"] != "Read it" || read["outputSchema"] == nil {
		t.Errorf("read tool descriptor = %v", read)
	}
	if _, has := ra["destructiveHint"]; has {
		t.Error("destructiveHint is meaningless on a read-only tool and should be left out")
	}
	wa := write["annotations"].(map[string]any)
	if wa["readOnlyHint"] != false || wa["destructiveHint"] != false || wa["idempotentHint"] != true {
		t.Errorf("write tool annotations = %v", wa)
	}

	readResult := got[1]["result"].(map[string]any)
	if sc, ok := readResult["structuredContent"].(map[string]any); !ok || sc["n"] != float64(1) {
		t.Errorf("structuredContent = %v, want the parsed JSON result", readResult["structuredContent"])
	}
	if _, has := got[2]["result"].(map[string]any)["structuredContent"]; has {
		t.Error("a tool without an output schema should not return structuredContent")
	}
}
