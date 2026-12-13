# Security

Valet is built for one person's wardrobe. Its security model is deliberately
small, and worth knowing before you put it on the internet.

## What protects it

- **Over stdio** there is no network surface: only the local client that
  started the process can talk to it.
- **Over HTTP** the whole of the access control is one static token
  (`VALET_TOKEN`, at least 24 characters; use `openssl rand -hex 32`). Anyone
  with the token can read and change the wardrobe. A wrong token gets a 404 so
  the endpoint cannot be discovered by probing.
- **Browser requests** from another origin are refused, which stops a web page
  driving a server on your network through your browser (DNS rebinding). Add
  trusted origins with `VALET_ALLOWED_ORIGINS`.
- **The web UI** exchanges the token for a revocable, server-side session.
  Only a hash of the session value is stored.
- **Server instructions are not writable over MCP.** They are the first thing
  the assistant reads; if a tool could change them, so could anything the
  assistant reads.

## What does not

- There is no per-user access control and no OAuth. If you need either, put
  Valet behind something that provides them.
- When the token is in the URL (`/mcp/<token>`, for clients that take only a
  URL), it can end up in proxy and access logs. Prefer
  `Authorization: Bearer` wherever the client supports it, and rotate the token
  if a log may have leaked.
- Back up the database. `valet --backup` takes a consistent copy while the
  server is running; `valet export` writes the whole wardrobe as JSON.

## Reporting a problem

Please report vulnerabilities privately through GitHub's
[security advisories](../../security/advisories/new) rather than in an issue.
