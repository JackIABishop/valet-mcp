package mcp

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxRequestBytes caps an incoming message. The largest legitimate request is a
// rewritten style brief section, which is a few kilobytes.
const maxRequestBytes = 1 << 20 // 1MB

// HTTPHandler serves MCP over HTTP at /mcp/<token>, for reaching the server
// from claude.ai as a custom connector.
//
// The token lives in the path rather than a header because claude.ai's custom
// connector configuration takes a URL and little else. For a single-user
// wardrobe database that is the right trade: it protects the write tools
// without the moving parts of a full OAuth exchange.
//
// A wrong token gets 404, not 401. A 401 confirms something is there to find.
func HTTPHandler(s *Server, token string) (http.Handler, error) {
	if len(strings.TrimSpace(token)) < 24 {
		return nil, fmt.Errorf("token must be at least 24 characters; generate one with: openssl rand -hex 32")
	}

	mux := http.NewServeMux()
	prefix := "/mcp/"

	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		supplied := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), "/")

		// Constant time, so the endpoint cannot be found by timing guesses.
		if subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
			http.NotFound(w, r)
			return
		}

		switch r.Method {
		case http.MethodPost:
			servePost(s, w, r)
		case http.MethodGet:
			// Server-initiated messages are not used, so there is no stream to
			// open. Saying so plainly beats a silent hang.
			w.Header().Set("Allow", "POST")
			http.Error(w, "this server does not open an event stream; POST JSON-RPC messages instead",
				http.StatusMethodNotAllowed)
		default:
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Registering the bare path explicitly suppresses ServeMux's automatic
	// 301 from /mcp to /mcp/. That redirect is a disclosure: it confirms
	// something is mounted there before any token has been supplied.
	mux.HandleFunc(strings.TrimSuffix(prefix, "/"), http.NotFound)

	// Anything outside the token path is not acknowledged at all.
	mux.HandleFunc("/", http.NotFound)

	return mux, nil
}

func servePost(s *Server, w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		http.Error(w, "could not read the request body", http.StatusBadRequest)
		return
	}

	resp, wantsReply := s.HandleMessage(r.Context(), body)
	if !wantsReply {
		// A notification is accepted and answered with nothing, per JSON-RPC.
		w.WriteHeader(http.StatusAccepted)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		// The status is already sent, so there is nowhere to report this but
		// the server log.
		fmt.Fprintf(logWriter, "valet: write response: %v\n", err)
	}
}

// logWriter is where HTTP-side diagnostics go. Kept separate from stdout, which
// belongs to the stdio transport's protocol stream.
var logWriter io.Writer = io.Discard

// SetLogWriter directs HTTP diagnostics somewhere visible.
func SetLogWriter(w io.Writer) { logWriter = w }
