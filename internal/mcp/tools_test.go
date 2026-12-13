package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/JackIABishop/valet-mcp/examples"
	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/portable"
)

// Every read tool that declares an output schema must return JSON matching
// it, on an empty database and a populated one. Clients may validate
// structuredContent against the schema and reject a mismatch.
func TestStructuredOutputMatchesDeclaredSchema(t *testing.T) {
	for _, populated := range []bool{false, true} {
		t.Run(fmt.Sprintf("populated=%v", populated), func(t *testing.T) {
			conn, err := db.Open(filepath.Join(t.TempDir(), "valet.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if populated {
				doc, err := portable.Read(bytes.NewReader(examples.DemoWardrobe))
				if err != nil {
					t.Fatal(err)
				}
				if err := portable.Import(context.Background(), conn, doc); err != nil {
					t.Fatal(err)
				}
			}

			for _, tool := range WardrobeTools(conn) {
				if tool.OutputSchema == nil {
					continue
				}
				text, err := tool.Handle(context.Background(), nil)
				if err != nil {
					t.Fatalf("%s: %v", tool.Name, err)
				}
				var got any
				if err := json.Unmarshal([]byte(text), &got); err != nil {
					t.Fatalf("%s returned non-JSON: %v", tool.Name, err)
				}
				if err := conforms(got, tool.OutputSchema, tool.Name); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestEveryToolIsAnnotatedAndTitled(t *testing.T) {
	for _, tool := range WardrobeTools(nil) {
		if tool.Title == "" {
			t.Errorf("%s has no title", tool.Name)
		}
		isRead := len(tool.Name) > 4 && tool.Name[:4] == "get_"
		if isRead != tool.Annotations.ReadOnly {
			t.Errorf("%s: readOnly = %v; get_ tools read, everything else writes", tool.Name, tool.Annotations.ReadOnly)
		}
	}
}

// conforms checks the subset of JSON Schema the output schemas use: type,
// properties, required and items.
func conforms(v any, schema map[string]any, path string) error {
	switch schema["type"] {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: got %T, want object", path, v)
		}
		if req, ok := schema["required"].([]string); ok {
			for _, k := range req {
				if _, has := obj[k]; !has {
					return fmt.Errorf("%s: missing required %q", path, k)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, sub := range props {
			if val, has := obj[k]; has {
				if err := conforms(val, sub.(map[string]any), path+"."+k); err != nil {
					return err
				}
			}
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: got %T, want array", path, v)
		}
		for i, el := range arr {
			if err := conforms(el, schema["items"].(map[string]any), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case "integer":
		if f, ok := v.(float64); !ok || f != float64(int64(f)) {
			return fmt.Errorf("%s: got %v, want integer", path, v)
		}
	case "number":
		if _, ok := v.(float64); !ok {
			return fmt.Errorf("%s: got %T, want number", path, v)
		}
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("%s: got %T, want string", path, v)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: got %T, want boolean", path, v)
		}
	}
	return nil
}

func TestReadOnlyRemovesEveryWriteTool(t *testing.T) {
	s := testServer(t, ReadOnly(WardrobeTools(nil))...)
	got := drive(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"log_outfit","arguments":{}}}`,
	)
	for _, tool := range got[0]["result"].(map[string]any)["tools"].([]any) {
		if ann := tool.(map[string]any)["annotations"].(map[string]any); ann["readOnlyHint"] != true {
			t.Errorf("%v is listed in read-only mode", tool.(map[string]any)["name"])
		}
	}
	if _, isErr := got[1]["error"]; !isErr {
		t.Error("a write tool must not be callable in read-only mode, even by a client that ignores the list")
	}
}
