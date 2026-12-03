package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func TestReadOnlyToolsCannotDispatchWrites(t *testing.T) {
	// No database is needed: an exposed write would fail for a different reason.
	var conn *sql.DB
	tools := ReadOnlyTools(WardrobeTools(conn))
	if len(tools) != 5 {
		t.Fatalf("read tools=%d, want5", len(tools))
	}
	s := testServer(t, tools...)
	raw := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_item","arguments":{"name":"Do not insert","category":"top"}}}`)
	resp, reply := s.HandleMessage(context.Background(), raw)
	if !reply || resp.Error == nil || resp.Error.Code != codeMethodNotFound {
		t.Fatal("write tool reachable in read-only mode")
	}
}

func TestDescriptorsDistinguishReadsAndWrites(t *testing.T) {
	s := testServer(t, okTool("get_wardrobe", "[]"), okTool("add_item", "{}"))
	ds := s.toolDescriptors()
	for i, read := range []bool{true, false} {
		a := ds[i]["annotations"].(map[string]any)
		if a["readOnlyHint"] != read || a["destructiveHint"] != !read || a["openWorldHint"] != false {
			t.Fatalf("annotations=%v", a)
		}
	}
}

func TestUnsupportedVersionNegotiatesSupportedRevision(t *testing.T) {
	s := testServer(t)
	for _, requested := range []string{protocolVersion, "2099-01-01", "2024-11-05"} {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": requested}})
		resp, _ := s.HandleMessage(context.Background(), raw)
		if resp.Result.(map[string]any)["protocolVersion"] != protocolVersion {
			t.Fatalf("advertised unsupported version %s", requested)
		}
	}
}

func TestInvalidEnvelopeIsRejectedWithoutRunningTool(t *testing.T) {
	called := false
	s := testServer(t, Tool{Name: "probe", Handle: func(context.Context, json.RawMessage) (string, error) { called = true; return "", nil }})
	resp, _ := s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"1.0","id":1,"method":"tools/call","params":{"name":"probe"}}`))
	if called || resp.Error == nil || resp.Error.Code != codeInvalidRequest {
		t.Fatal("invalid JSON-RPC envelope dispatched")
	}
}
