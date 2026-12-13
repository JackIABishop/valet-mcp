package mcp

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxRequestBytes caps an incoming message. The largest legitimate request is a
// rewritten style brief section, which is a few kilobytes.
const maxRequestBytes = 1 << 20 // 1MB

// HTTPOptions tunes the HTTP transport. The zero value is safe.
type HTTPOptions struct {
	// AllowedOrigins are extra browser origins, such as
	// "http://localhost:6274" for the MCP Inspector, that may call the
	// endpoint. Requests with no Origin header (every non-browser client)
	// and same-origin requests are always allowed.
	AllowedOrigins []string
}

// HTTPHandler serves MCP over Streamable HTTP for remote clients.
//
// There are two ways to present the token, because clients differ:
//
//   - POST /mcp/<token>, for clients whose connector setup takes a URL and
//     nothing else, such as a claude.ai custom connector.
//   - POST /mcp with "Authorization: Bearer <token>", for everything else.
//     A header stays out of access logs, so prefer it where the client allows.
//
// For a single-user wardrobe database a static token is the right trade: it
// protects the write tools without the moving parts of an OAuth server.
//
// A wrong or missing token gets 404, not 401. A 401 confirms something is
// there to find.
func HTTPHandler(s *Server, token string, opts ...HTTPOptions) (http.Handler, error) {
	if len(strings.TrimSpace(token)) < 24 {
		return nil, fmt.Errorf("token must be at least 24 characters; generate one with: openssl rand -hex 32")
	}
	var o HTTPOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	allowed := make(map[string]bool, len(o.AllowedOrigins))
	for _, origin := range o.AllowedOrigins {
		if origin = strings.TrimRight(strings.TrimSpace(origin), "/"); origin != "" {
			allowed[origin] = true
		}
	}

	serve := func(w http.ResponseWriter, r *http.Request) {
		// Checked only after the token, so an unauthenticated caller learns
		// nothing about what a valid request would need.
		if !originAllowed(r, allowed) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !SupportsVersion(v) {
			http.Error(w, fmt.Sprintf("unsupported MCP-Protocol-Version %q; this server speaks %s",
				v, strings.Join(supportedVersions, ", ")), http.StatusBadRequest)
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
	}

	mux := http.NewServeMux()
	const prefix = "/mcp/"

	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		supplied := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), "/")
		if !tokenMatches(supplied, token) {
			http.NotFound(w, r)
			return
		}
		serve(w, r)
	})

	// Registering the bare path explicitly also suppresses ServeMux's
	// automatic 301 from /mcp to /mcp/, which would confirm something is
	// mounted there before any token has been supplied.
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		scheme, supplied, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || !tokenMatches(strings.TrimSpace(supplied), token) {
			http.NotFound(w, r)
			return
		}
		serve(w, r)
	})

	// Anything else is not acknowledged at all.
	mux.HandleFunc("/", http.NotFound)

	return mux, nil
}

// tokenMatches compares in constant time, so the token cannot be recovered
// by timing guesses.
func tokenMatches(supplied, token string) bool {
	return subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) == 1
}

// originAllowed implements the transport's defence against DNS rebinding: a
// browser page on another site must not be able to drive the server. Requests
// without an Origin header are not from a browser and are allowed.
func originAllowed(r *http.Request, allowed map[string]bool) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if allowed[strings.TrimRight(origin, "/")] {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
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
