# Changelog

## 1.0.0

First public release.

- MCP server over stdio and Streamable HTTP, implemented without an SDK, for
  protocol revisions 2025-06-18, 2025-03-26 and 2024-11-05
- Ten wardrobe tools, all annotated; three return structured output
- `--read-only-tools` to offer only the read tools
- `valet demo`, `valet import`, `valet export` and `valet config`
- Per-installation settings for server instructions and the fit card
- Versioned SQLite migrations
- Web UI for browsing, logging and editing over HTTP
- Bearer or path-token access, Origin validation and revocable web sessions
- CI with the MCP Inspector over both transports; release binaries and a
  container image
