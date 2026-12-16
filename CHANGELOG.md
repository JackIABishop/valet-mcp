# Changelog

## Unreleased

- A day can hold more than one outfit. `log_outfit` takes `add_another` to add
  one and `outfit_id` to correct a specific outfit in place; a plain re-log of
  a day with several outfits is refused rather than guessed at. Migration 0005
  drops the unique index on `outfits.worn_on`; no rows change.
- `wear_count` counts days worn, so a piece in two of a day's outfits, or in
  two roles of one, counts once.
- `log_outfit` results include `action` and `other_outfits_today`.
- `log_outfit` is no longer annotated idempotent.
- The web log form has an "another outfit for this day" checkbox.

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
