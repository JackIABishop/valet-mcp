# Design decisions

Short records of the choices Valet rests on: what was decided, why, and what
it cost. Each one is a decision someone could reasonably have made the other
way.

## 1. Facts in the server, judgement in the model

**Decision.** Valet answers factual questions (what is owned, what is
cool-toned, what has not been worn in three weeks) and never recommends. There
is no `suggest_outfit` tool.

**Why.** Styling is judgement. It depends on the weather, the day, the mood
and rules written in prose, which is exactly what a language model is good at
and what a SQL query is bad at. A recommendation tool would either be a weak
imitation of the model's own reasoning, or it would quietly become the place
the real decisions get made, where nobody can see or argue with them.
Keeping the server to facts means every recommendation is made in the open,
in the conversation, with its reasons.

**Cost.** The assistant has to make three calls (brief, wardrobe, rotation)
before it can suggest anything. The server instructions tell it to do so.

## 2. The style brief is prose, versioned, and served whole

**Decision.** Styling rules live as markdown sections in
`style_brief_sections` and `style_brief_versions`. They are never broken down
into rows. `get_style_brief` returns every current section in one call, with
no pagination. A rewrite supersedes the previous version, which stays on
record but is no longer served.

**Why.** Valet replaced a long styling notes document, and its failure mode
was contradiction: two rules on the same subject, written months apart, with
whichever was read first winning. Versioned sections make that structurally
impossible, because there is only ever one current text per subject. Serving
the brief whole means a rule the assistant did not see does not exist. No
"page two" can be skipped.

**Cost.** The brief has to stay small enough to send on every styling
conversation. That pressure is useful: it keeps the rules short.

## 3. Cooldown means unavailable, not "avoid repeating"

**Decision.** `cooldown_days` is how long a worn item is physically out of
action: in the wash, or drying out. Socks are seven days; watches, belts and
fragrances are zero. Whether to repeat something is the assistant's call,
using `last_worn` and `wear_count`.

**Why.** An earlier version used cooldown as a style rule ("don't wear the
same watch two days running"). The assistant then treated a good watch as
forbidden. Availability is a fact; variety is a judgement (see decision 1).

## 4. No MCP SDK

**Decision.** The protocol is implemented directly: JSON-RPC 2.0 framing,
`initialize`, `ping`, `tools/list` and `tools/call`, over stdio and Streamable
HTTP.

**Why.** Valet needs a small, stable slice of the protocol. Written out, it is
a few hundred lines that are easy to read and test, and the binary has no
dependency apart from SQLite. It is also the best way to understand what MCP
actually is; see [building-an-mcp-server.md](building-an-mcp-server.md).

**Cost.** Protocol changes have to be tracked by hand. The supported revisions
are listed in `internal/mcp/server.go`, and the CI conformance job runs the
reference Inspector against the server to catch drift.

## 5. One dispatcher for both transports

**Decision.** stdio and HTTP both hand raw messages to
`Server.HandleMessage`. A test sends the same request through each and
requires byte-identical responses.

**Why.** "Works locally, breaks on the connector" is the bug that is hardest
to diagnose from a phone. With one dispatcher, a tool behaving differently by
transport is impossible by construction rather than by discipline.

## 6. A static token, and 404 for a wrong one

**Decision.** HTTP access is one token, in a header or in the URL path. A
wrong or missing token gets 404, the same as a path that does not exist.

**Why.** It is a single-user database. OAuth would add a server, a client
registration flow and a lot of moving parts to protect one person's
wardrobe. The URL form exists because some connectors accept only a URL. 404
rather than 401 means probing cannot confirm that anything is there.

**Cost.** No per-client revocation: rotating the token disconnects
everything. [SECURITY.md](../SECURITY.md) lists the trade-offs.

## 7. Personal things are data, not code

**Decision.** The server instructions, the fit card's date format and role
labels, fit directions and the style brief all live in the database. The
binary contains nothing about any one owner.

**Why.** It is what makes one binary serve anyone's wardrobe. It also keeps
the instructions out of reach of the assistant: settings are changed with
`valet config`, never over MCP. If a tool could rewrite the instructions,
anything the assistant reads could too.

## 8. Never-worn is not stale

**Decision.** `get_rotation_state` reports items that have never been logged
separately from items that were worn and then left.

**Why.** Before any history exists the entire wardrobe has never been worn.
Folded into one list, the three pieces that have genuinely been forgotten are
buried under two hundred that simply have no data yet.

## 9. Several outfits a day, each corrected in place

**Decision.** A date can hold more than one outfit. `log_outfit` adds one with
`add_another`, and corrects one in place with `outfit_id`, keeping its id. With
neither, a date with no outfit gets one and a date with exactly one is
corrected; a date with several is refused until the caller says which. Wear
counts are days worn, so a piece under both of a day's outfits counts once.

**Why.** A fit changes after it is confirmed: it rains, a meeting moves. The
record should reflect what was worn, not every draft of it, so correcting stays
the default for a single-outfit day. But an office fit and an evening fit are
two records, not drafts of one, and the first version of Valet, with a unique
`worn_on`, silently replaced the office fit when the evening one was logged.
Refusing an ambiguous re-log is safer than guessing which outfit was meant.
`log_outfit` is no longer annotated idempotent, since `add_another` twice logs
two outfits.
