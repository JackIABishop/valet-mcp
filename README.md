# Valet

[![CI](https://github.com/JackIABishop/valet-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/JackIABishop/valet-mcp/actions/workflows/ci.yml)

A wardrobe database that an AI stylist can query directly, over the
[Model Context Protocol](https://modelcontextprotocol.io).

Valet knows what you own, what you wore and when, what is in the wash and what
has gone unworn for a month. It hands those facts to Claude (or any MCP client),
and the assistant does the styling.

**Valet does not pick outfits.** There is deliberately no `suggest_outfit`
tool. The server holds facts, the model holds the judgement, and neither does
the other's job. [Why that matters →](docs/design.md#1-facts-in-the-server-judgement-in-the-model)

![Wardrobe grid](docs/screenshots/wardrobe-desktop.png)

## Try it in two minutes

You need Go 1.25 or later, or a binary from the
[releases page](https://github.com/JackIABishop/valet-mcp/releases).

```bash
go install github.com/JackIABishop/valet-mcp/cmd/valet@latest
valet demo --db ~/valet-demo.db
```

That builds a database for "Alex": 41 items, six fit directions, a short
style brief and a week of outfit history. Then add Valet to Claude Desktop
(`~/Library/Application Support/Claude/claude_desktop_config.json` on macOS):

```json
{
  "mcpServers": {
    "valet": {
      "command": "/Users/you/go/bin/valet",
      "args": ["--db", "/Users/you/valet-demo.db"]
    }
  }
}
```

Restart Claude Desktop, then ask *"What should I wear to the office tomorrow?"*
or *"What haven't I worn in a while?"*

## The tools

| Tool | Does | |
|---|---|---|
| `get_style_brief` | Every styling rule, whole, in one call | read |
| `get_wardrobe` | Items with last worn, wear count, cooldown and location, filterable | read · structured |
| `get_rotation_state` | What has gone stale, and which fit directions are under-used | read · structured |
| `get_outfit_history` | What was worn over a date range, with the weather as forecast | read · structured |
| `get_changeover_plan` | What to swap between wardrobe and storage for a new season | read |
| `log_outfit` | Records a fit and returns it as a markdown fit card | write |
| `add_item` | New purchases and wishlist entries | write |
| `update_items` | Bulk field changes, with every previous value logged | write |
| `update_style_brief` | Rewrites a rule, superseding the old version | write |
| `move_items` | Moves pieces between the wardrobe and storage | write |

Every tool carries MCP annotations (read-only, destructive, idempotent), so a
client can auto-approve the reads and ask before the writes. To rule out
changes entirely, start it with `--read-only-tools` and the five write tools
are not offered at all. The three
*structured* tools also declare an output schema and return
`structuredContent`.

A logged outfit comes back as a **fit card**, ready to keep in notes or a
journal:

```
🌧️ January 6 — Office + client lunch

Charcoal on charcoal with the collar doing the work.

── CLOTHES ──
🧦 Socks: Navy ribbed socks
👕 Top: White oxford shirt
👖 Trousers: Charcoal flannel trousers
🧥 Layer: Charcoal lambswool crewneck
🧥 Layer: Black raincoat
👔 Belt: Black leather belt
👞 Shoes: Black penny loafers

── ACCESSORIES ──
⌚ Watch: Steel field watch — black strap

── FINISHING ──
☔ Extras: Umbrella

When: 2026-01-06
```

## Your own wardrobe

Without `--db`, Valet keeps its database at `valet/valet.db` in your user
config folder (`~/Library/Application Support` on macOS, `~/.config` on
Linux), so every client and shell finds the same one.

Write your wardrobe as JSON and import it into a new database.
[`examples/demo-wardrobe.json`](examples/demo-wardrobe.json) is a complete
example; [docs/wardrobe-format.md](docs/wardrobe-format.md) describes every
field.

```bash
valet import my-wardrobe.json
valet export > backup.json     # the same format back out
```

Anything personal is configuration, not code:

```bash
valet config set instructions - < my-instructions.md
valet config set fit.date_format dmy
valet config set fit.labels '{"wearable":"Tracker"}'
valet config list
```

`instructions` are what the assistant reads when it connects: your name, where
to check the weather, what to do once you confirm a fit. Run
`valet config get instructions` to see the default.

## Remote access and the web UI

`--http` serves the same tools over Streamable HTTP, along with a small web
interface for browsing the wardrobe, logging outfits and checking rotation
from a phone.

```bash
export VALET_TOKEN=$(openssl rand -hex 32)
valet --http :8080
```

| Client | Connects to |
|---|---|
| Anything that can send a header | `POST /mcp` with `Authorization: Bearer $VALET_TOKEN` |
| claude.ai custom connector (URL only) | `https://your-host/mcp/$VALET_TOKEN` |
| A browser | `https://your-host/`, unlocked with the token |

| Log an outfit | Rotation | Edit an item |
|---|---|---|
| ![Outfit logger](docs/screenshots/outfit-log-mobile.png) | ![Rotation](docs/screenshots/rotation-mobile.png) | ![Item editor](docs/screenshots/item-edit-mobile.png) |

Read [SECURITY.md](SECURITY.md) before putting it on the internet. One
token is the whole of the access control, by design.
[docs/deploying.md](docs/deploying.md) covers Fly.io and Docker.

## How it is built

- **No MCP SDK.** The protocol layer is under 500 lines of Go, comments included, on top of
  JSON-RPC: [docs/building-an-mcp-server.md](docs/building-an-mcp-server.md)
  walks through it. The only dependency is a pure-Go SQLite driver, so the
  binary cross-compiles with `CGO_ENABLED=0`.
- **One dispatcher, two transports.** stdio and HTTP both call the same
  `HandleMessage`. A test asserts byte-identical responses, so they cannot
  drift.
- **SQLite with versioned migrations** in `PRAGMA user_version`. A database
  from a newer Valet is refused rather than guessed at.
- **Tested against a real client.** CI runs the official
  [MCP Inspector](https://github.com/modelcontextprotocol/inspector) against a
  demo database over both transports, which validates structured output
  against the declared schemas.

The decisions behind it, and what was rejected, are in
[docs/design.md](docs/design.md).

```
cmd/valet/          CLI: serve, demo, import, export, config, backup
internal/mcp/       the protocol: JSON-RPC dispatch, stdio and HTTP transports, tools
internal/db/        SQLite schema, migrations, queries
internal/fit/       the fit card renderer
internal/portable/  JSON import and export
internal/web/       the browser UI
examples/           the demo wardrobe, embedded into the binary
```

## Development

```bash
go test -race ./...
go build -o valet ./cmd/valet && scripts/conformance.sh ./valet   # needs Node and jq
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | ./valet --db demo.db
```

## Licence

MIT. Dependency licences are listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) and included with every
release.
