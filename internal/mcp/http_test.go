package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef"

func httpServer(t *testing.T) http.Handler {
	t.Helper()

	s := testServer(t, Tool{
		Name:   "echo",
		Handle: func(context.Context, json.RawMessage) (string, error) { return "echoed", nil },
	})
	h, err := HTTPHandler(s, testToken)
	if err != nil {
		t.Fatalf("HTTPHandler: %v", err)
	}
	return h
}

func post(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The endpoint sits on the public internet, so a wrong token must not confirm
// that anything is there to find. 404, never 401.
func TestWrongTokenIsIndistinguishableFromNothingBeingThere(t *testing.T) {
	h := httpServer(t)

	for _, path := range []string{
		"/mcp/wrong-token-entirely-here-padding",
		"/mcp/",
		"/mcp",
		"/",
		"/健康",
	} {
		rec := post(t, h, path, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", path, rec.Code)
		}
		if strings.Contains(strings.ToLower(rec.Body.String()), "unauthor") {
			t.Errorf("POST %s leaked that authentication exists: %q", path, rec.Body.String())
		}
	}
}

func TestCorrectTokenServesTheSameToolsAsStdio(t *testing.T) {
	h := httpServer(t)

	rec := post(t, h, "/mcp/"+testToken, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	tools := resp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "echo" {
		t.Errorf("tools = %v, want the same set stdio serves", tools)
	}
}

// A notification takes no response over HTTP either, so it is accepted with an
// empty body rather than answered.
func TestNotificationOverHTTPIsAcceptedWithNoBody(t *testing.T) {
	h := httpServer(t)

	rec := post(t, h, "/mcp/"+testToken, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rec.Code != http.StatusAccepted {
		t.Errorf("status = %d, want 202", rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "" {
		t.Errorf("body = %q, want empty", body)
	}
}

// No server-initiated messages are used, so there is no stream to open. Saying
// so beats leaving a client hanging.
func TestGetIsRejectedWithAnExplanation(t *testing.T) {
	h := httpServer(t)

	req := httptest.NewRequest(http.MethodGet, "/mcp/"+testToken, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
	if rec.Header().Get("Allow") != "POST" {
		t.Errorf("Allow = %q, want POST", rec.Header().Get("Allow"))
	}
}

// A weak token is refused at construction, where it can still be fixed, rather
// than quietly protecting nothing in production.
func TestHTTPHandlerRefusesAShortToken(t *testing.T) {
	s := testServer(t)

	for _, token := range []string{"", "   ", "short", strings.Repeat("a", 23)} {
		if _, err := HTTPHandler(s, token); err == nil {
			t.Errorf("HTTPHandler accepted token %q, want a refusal", token)
		}
	}

	if _, err := HTTPHandler(s, strings.Repeat("a", 24)); err != nil {
		t.Errorf("HTTPHandler rejected a 24-character token: %v", err)
	}
}

// Both transports must answer identically; the whole point of routing them
// through one HandleMessage is that they cannot drift apart.
func TestHTTPAndStdioProduceTheSameResponse(t *testing.T) {
	const call = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{}}}`

	s := testServer(t, Tool{
		Name:   "echo",
		Handle: func(context.Context, json.RawMessage) (string, error) { return "echoed", nil },
	})

	overStdio := drive(t, s, call)[0]

	h, err := HTTPHandler(s, testToken)
	if err != nil {
		t.Fatalf("HTTPHandler: %v", err)
	}
	rec := post(t, h, "/mcp/"+testToken, call)

	var overHTTP map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &overHTTP); err != nil {
		t.Fatalf("decode HTTP response: %v", err)
	}

	stdioJSON, _ := json.Marshal(overStdio)
	httpJSON, _ := json.Marshal(overHTTP)
	if string(stdioJSON) != string(httpJSON) {
		t.Errorf("transports disagree:\n stdio: %s\n  http: %s", stdioJSON, httpJSON)
	}
}

func TestBearerTokenOnTheBarePath(t *testing.T) {
	h := httpServer(t)
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	for _, c := range []struct {
		header string
		want   int
	}{
		{"Bearer " + testToken, http.StatusOK},
		{"bearer " + testToken, http.StatusOK},
		{"Bearer wrong-token-padding-padding-pad", http.StatusNotFound},
		{"Basic " + testToken, http.StatusNotFound},
		{testToken, http.StatusNotFound},
		{"", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("Authorization %q: status %d, want %d", c.header, rec.Code, c.want)
		}
	}
}

// A page on another site must not be able to drive the server from a
// visitor's browser, even if it somehow has the URL.
func TestCrossOriginBrowserRequestsAreRefused(t *testing.T) {
	s := testServer(t, okTool("echo", "echoed"))
	h, err := HTTPHandler(s, testToken, HTTPOptions{AllowedOrigins: []string{"http://localhost:6274/"}})
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		origin string
		want   int
	}{
		{"", http.StatusOK},                      // not a browser
		{"https://example.com", http.StatusOK},   // same origin as the request
		{"http://localhost:6274", http.StatusOK}, // explicitly allowed
		{"https://evil.example", http.StatusForbidden},
		{"null", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "https://example.com/mcp/"+testToken,
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("Origin %q: status %d, want %d", c.origin, rec.Code, c.want)
		}
	}
}

func TestUnsupportedProtocolVersionHeaderIsRejected(t *testing.T) {
	h := httpServer(t)
	for _, c := range []struct {
		version string
		want    int
	}{
		{"", http.StatusOK},
		{LatestProtocolVersion(), http.StatusOK},
		{"2024-11-05", http.StatusOK},
		{"1999-01-01", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp/"+testToken,
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if c.version != "" {
			req.Header.Set("MCP-Protocol-Version", c.version)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("MCP-Protocol-Version %q: status %d, want %d", c.version, rec.Code, c.want)
		}
	}
}
