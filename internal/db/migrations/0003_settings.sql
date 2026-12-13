-- 0003: per-installation settings.
--
-- Everything that makes one Valet differ from another (the server
-- instructions, how a fit card is labelled, how its date is written) lives
-- here rather than in code, so the same binary serves anyone's wardrobe.
--
-- Settings are deliberately not writable over MCP. The server instructions in
-- particular are what the assistant reads first; letting the assistant rewrite
-- them would let anything it reads rewrite them too.
CREATE TABLE settings (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);
