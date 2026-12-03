# Security

Valet MCP is a local, single-user stdio server. Keep database files and backups
private; they may contain preferences, sizes, notes and location-related history.
Do not point this release candidate at another running installation's database.
Use client-side approvals or `--read-only-tools` to control tool access.

There is no HTTP endpoint in this candidate. Do not wrap it in a public web
endpoint without an authentication, origin-validation and protocol review.

For a suspected vulnerability, use GitHub private vulnerability reporting once a
public repository has been created and enabled for it. Until then, use the
maintainer's existing private channel. Do not post tokens, databases or personal
exports in a public issue. This preview has no published support or response SLA.
