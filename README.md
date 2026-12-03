# Valet MCP

**Give your AI assistant the tools to manage your wardrobe.**

Connect Valet to an AI assistant that supports local MCP servers. Your assistant
can add and update clothing, manage wishlists and storage, record outfits,
check wear history and rotation, and maintain your styling preferences. Valet
stores the wardrobe facts; your assistant handles the conversation and styling.

Each user has their own local SQLite database. No personal wardrobe, outfit
history or credentials are shipped with the code. Optional demo data is fictional.
Valet has no AI model, model API key or task-manager dependency. Your assistant
handles any separate apps or workflows.

This first release candidate uses **MCP over stdio**: your client launches a local
process. Use an assistant/client that supports that connection method. This
candidate is not a remote HTTP connector for cloud-only clients, and it has no
hosted service or account to sign up for.

## Quick start

Requires Go 1.25.5 or later; use a current patched toolchain for release builds
(the candidate CI uses Go 1.27.4). Run from a new checkout:

```sh
go test ./...
go build -o bin/valet ./cmd/valet
./bin/valet --db ./demo.db --demo
```

The demo contains three fictional garments and a neutral preference section.
It refuses to overwrite items, outfits, preferences or directions. Omit `--demo`
to start empty and add your own items/preferences through MCP.

Connect with the stdio configuration supported by your MCP client, for example:

```json
{
  "mcpServers": {
    "valet": {
      "command": "/absolute/path/to/valet-mcp/bin/valet",
      "args": ["--db", "/absolute/path/to/valet-mcp/demo.db"]
    }
  }
}
```

Use absolute paths. Do not copy an existing personal database into this preview:
public-release development is deliberately separate from any running installation.
When `--db` is omitted, the database is `valet-mcp/wardrobe.db` beneath the OS user
configuration directory, rather than a file in the current working directory.

## Tools

| Query tools | Mutation tools |
| --- | --- |
| `get_style_brief` | `add_item` |
| `get_wardrobe` | `update_items` |
| `get_rotation_state` | `log_outfit` |
| `get_outfit_history` | `update_style_brief` |
| `get_changeover_plan` | `move_items` |

Read the style brief first. Add your own rules with `update_style_brief`, using a
new section slug, title, text and explanation of the change. Updating a section
keeps previous versions but serves only the latest one. Outfit logging returns
the outfit ID, ISO wear date, resolved wardrobe items and readable markdown.
The assistant obtains weather separately for the user's actual location.

An outfit has one record per date. Logging that date again replaces its item list;
confirm the complete outfit before doing so. This preview does not distinguish a
confirmed future plan from clothing actually worn. Treat future entries as plans.

Start with `--read-only-tools` to expose only the five query tools. Write tools are
removed from discovery and dispatch, not merely labelled. This flag controls the
MCP API: opening the database still creates/migrates schema and reference defaults;
it is not a filesystem read-only mode. Normal mode exposes all ten tools, so use
your client's approval controls. Tool annotations describe behaviour; they are not
a permission system. There is no shell, network-fetch or automatic posting tool.

## Backup and restore

```sh
./bin/valet --db ./demo.db --backup ./backup.db
./bin/valet --db ./restored.db --restore ./backup.db
```

Backups use SQLite's online backup API and an integrity check. Restores refuse to
overwrite an existing destination without `--force`. Keep backups on a separate
backed-up device; this command does not upload them. Protect the directory that
contains your database and backups. Existing databases from other installations
are not a supported migration path for this preview.

## Compatibility and development

The implemented MCP revision is **2025-06-18**. Unsupported version requests are
answered with that supported revision so a client can accept it or disconnect.
The server supports initialize, ping, tools/list and tools/call over newline JSON.
Diagnostics use stderr. HTTP, OAuth, a hosted service and a web UI are outside this
first public candidate; they are not enabled by this binary.

```sh
go test -race ./...
go vet ./...
```

Tests use temporary databases. CI is configured to build and test on Linux and macOS, and build
a Windows binary. It uses read-only repository permissions and no deployment.
See [SECURITY.md](SECURITY.md) for reporting and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)
for dependencies. The proposed project licence is [MIT](LICENSE).
