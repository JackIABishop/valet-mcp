-- Valet — wardrobe and outfit database
-- SQLite. Single user. Replaces the source document as the source of truth.
--
-- Two halves, deliberately treated differently:
--   * The inventory (items, outfits, wear history) is tabular and lives in tables.
--   * The styling rules (the "Brain") stay as prose in style_brief_*, served whole.
--     They are versioned, never decomposed — a correction supersedes its predecessor
--     instead of accumulating alongside it.

PRAGMA foreign_keys = ON;

-- ===========================================================================
-- Reference: per-category behaviour
-- ===========================================================================

-- cooldown_days: how long after wearing before an item may be recommended again.
--   Socks default to 7 — a worn pair is in the wash, not in the wardrobe.
-- stale_days: how long unworn before the item is flagged in a rotation review.
CREATE TABLE category_defaults (
    category       TEXT PRIMARY KEY,
    cooldown_days  INTEGER NOT NULL DEFAULT 0,
    stale_days     INTEGER NOT NULL DEFAULT 60
);

-- ===========================================================================
-- items — every physical thing owned
-- ===========================================================================
CREATE TABLE items (
    id             INTEGER PRIMARY KEY,
    name           TEXT NOT NULL,
    category       TEXT NOT NULL REFERENCES category_defaults(category),
    subcategory    TEXT,                       -- shirt / polo / crewneck / loafer ...

    -- Palette. colour_temp drives the warm/cool pairing rule, which is non-negotiable.
    colour_temp    TEXT CHECK (colour_temp IN ('warm','cool','neutral')),
    colour         TEXT,                       -- human shade: 'charcoal', 'burgundy'

    formality      TEXT CHECK (formality IN ('casual','smart-casual','office','formal')),
    season         TEXT CHECK (season IN ('summer','winter','transitional','all-season')),
    status         TEXT NOT NULL DEFAULT 'active'
                     CHECK (status IN ('active','holiday-only','wishlist','donated','retired')),

    brand          TEXT,
    size           TEXT,

    -- Where the piece physically is. Storage is still in the house and can be
    -- fetched, so an item there is available but not immediately to hand —
    -- worth mentioning in a recommendation, never a reason to exclude it.
    location       TEXT NOT NULL DEFAULT 'wardrobe'
                     CHECK (location IN ('wardrobe','storage')),
    location_changed_at TEXT,

    -- Styling rules belonging to this specific piece, carried verbatim from Valet:
    -- "never tucked", "never navy in an office context", "trainers only".
    -- These travel with the item so they can never be separated from it.
    notes          TEXT,

    -- Overrides the category default when this one piece behaves differently.
    cooldown_days  INTEGER,
    stale_days     INTEGER,

    image_url      TEXT,
    acquired_on    TEXT,
    created_at     TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at     TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_items_category  ON items(category, status);
CREATE INDEX idx_items_temp      ON items(colour_temp);
CREATE INDEX idx_items_status    ON items(status);
CREATE INDEX idx_items_location  ON items(location);

CREATE TRIGGER items_touch AFTER UPDATE ON items
BEGIN
    UPDATE items SET updated_at = datetime('now') WHERE id = NEW.id;
END;

-- Free-form grouping: 'deep-winter-core', 'uae-only', 'gym'.
CREATE TABLE tags (
    id    INTEGER PRIMARY KEY,
    name  TEXT NOT NULL UNIQUE
);

CREATE TABLE item_tags (
    item_id  INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    tag_id   INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
    PRIMARY KEY (item_id, tag_id)
);

-- ===========================================================================
-- directions — named fit archetypes to rotate across
--
-- A direction is a *look*, not a property of a garment, so outfits point at one.
-- status lets a retired direction stay on record without staying selectable:
-- "shirt + dark jeans" was ruled out and must not resurface as a suggestion.
-- ===========================================================================
CREATE TABLE directions (
    id                    INTEGER PRIMARY KEY,
    name                  TEXT NOT NULL UNIQUE,
    description           TEXT,
    occasion              TEXT,                -- 'office', 'casual', 'smart-casual'
    target_per_fortnight  REAL,
    status                TEXT NOT NULL DEFAULT 'active'
                            CHECK (status IN ('active','under-review','retired')),
    created_at            TEXT NOT NULL DEFAULT (datetime('now'))
);

-- Typical pieces for a direction. Advisory — a direction is a shape, not a uniform.
CREATE TABLE direction_items (
    direction_id  INTEGER NOT NULL REFERENCES directions(id) ON DELETE CASCADE,
    item_id       INTEGER NOT NULL REFERENCES items(id)      ON DELETE CASCADE,
    role          TEXT,
    PRIMARY KEY (direction_id, item_id)
);

-- ===========================================================================
-- outfits — one row per day worn
--
-- Carries everything needed to re-render the fit drop exactly as it was issued,
-- so a logged outfit can be reproduced as markdown months later.
-- ===========================================================================
CREATE TABLE outfits (
    id                  INTEGER PRIMARY KEY,
    worn_on             TEXT NOT NULL,          -- ISO date, YYYY-MM-DD
    title               TEXT,                   -- 'Office + Haircut'
    description         TEXT,                   -- the one-line style description
    occasion            TEXT NOT NULL DEFAULT 'casual',
    direction_id        INTEGER REFERENCES directions(id) ON DELETE SET NULL,

    -- Weather as forecast at the time. Cached, never re-fetched: this records
    -- what the fit was built *for*, not what the day turned out to be.
    weather_emoji       TEXT,
    weather_temp_c      REAL,
    weather_low_c       REAL,
    weather_rain_pct    INTEGER,
    weather_conditions  TEXT,
    uv_index            INTEGER,

    -- Lines in the fit drop that aren't a wardrobe item.
    spf_note            TEXT,
    extras_note         TEXT,

    rating              INTEGER CHECK (rating BETWEEN 1 AND 5),
    notes               TEXT,
    created_at          TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at          TEXT NOT NULL DEFAULT (datetime('now'))
);

-- One outfit per day: re-confirming a changed fit corrects the record in place
-- rather than leaving two versions of the same morning.
CREATE UNIQUE INDEX idx_outfits_worn_on ON outfits(worn_on);

CREATE TRIGGER outfits_touch AFTER UPDATE ON outfits
BEGIN
    UPDATE outfits SET updated_at = datetime('now') WHERE id = NEW.id;
END;

-- role drives the order and emoji of the rendered fit drop.
-- detail carries the variation worn: 'black/tan NATO', 'sleeves pushed'.
CREATE TABLE outfit_items (
    outfit_id  INTEGER NOT NULL REFERENCES outfits(id) ON DELETE CASCADE,
    item_id    INTEGER NOT NULL REFERENCES items(id)   ON DELETE CASCADE,
    role       TEXT NOT NULL,
    detail     TEXT,
    PRIMARY KEY (outfit_id, item_id, role)
);

CREATE INDEX idx_outfit_items_item ON outfit_items(item_id);

-- ===========================================================================
-- style_brief — the Brain, versioned
--
-- Stored as whole markdown sections rather than shredded into rows. Editing a
-- section writes a new version; the previous one stays readable but stops being
-- served. This is the structural fix for the two contradictory sunglasses rules.
-- ===========================================================================
CREATE TABLE style_brief_sections (
    id         INTEGER PRIMARY KEY,
    slug       TEXT NOT NULL UNIQUE,           -- 'sunglasses', 'weather', 'personality'
    title      TEXT NOT NULL,
    position   INTEGER NOT NULL DEFAULT 100,   -- order served to the assistant
    active     INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE style_brief_versions (
    id          INTEGER PRIMARY KEY,
    section_id  INTEGER NOT NULL REFERENCES style_brief_sections(id) ON DELETE CASCADE,
    body_md     TEXT NOT NULL,
    note        TEXT,                          -- why it changed
    created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_brief_versions ON style_brief_versions(section_id, id DESC);

-- The brief as it currently stands: newest version of each active section.
CREATE VIEW style_brief_current AS
SELECT s.id           AS section_id,
       s.slug,
       s.title,
       s.position,
       v.body_md,
       v.created_at   AS updated_at,
       v.id           AS version_id
FROM   style_brief_sections s
JOIN   style_brief_versions v ON v.id = (
           SELECT id FROM style_brief_versions
           WHERE section_id = s.id ORDER BY id DESC LIMIT 1
       )
WHERE  s.active = 1;

-- ===========================================================================
-- change_log — what changed, when, and what it said before
-- ===========================================================================
CREATE TABLE change_log (
    id           INTEGER PRIMARY KEY,
    entity_type  TEXT NOT NULL,                -- 'item', 'outfit', 'style_brief', 'direction'
    entity_id    INTEGER,
    action       TEXT NOT NULL,                -- 'create', 'update', 'delete', 'import'
    field        TEXT,
    old_value    TEXT,
    new_value    TEXT,
    note         TEXT,
    source       TEXT NOT NULL DEFAULT 'app',  -- 'app', 'mcp', 'import'
    changed_at   TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX idx_change_log_entity ON change_log(entity_type, entity_id, id DESC);
CREATE INDEX idx_change_log_time   ON change_log(changed_at DESC);

-- ===========================================================================
-- Derived views — wear history is calculated, never stored, so it cannot
-- drift out of step with the outfits it comes from.
-- ===========================================================================

CREATE VIEW worn_log AS
SELECT oi.item_id,
       o.worn_on AS date,
       o.id      AS outfit_id,
       oi.role,
       o.occasion
FROM   outfit_items oi
JOIN   outfits o ON o.id = oi.outfit_id;

-- Per-item rotation state, with cooldown and staleness resolved against
-- the item override first and the category default second.
CREATE VIEW item_availability AS
SELECT i.id                AS item_id,
       i.name,
       i.category,
       i.subcategory,
       i.colour_temp,
       i.formality,
       i.season,
       i.status,
       i.location,
       i.colour,
       i.brand,
       i.size,
       i.notes,
       COUNT(w.date)       AS wear_count,
       MAX(w.date)         AS last_worn,
       CAST(julianday('now') - julianday(MAX(w.date)) AS INTEGER) AS days_since_worn,
       COALESCE(i.cooldown_days, cd.cooldown_days) AS cooldown_days,
       COALESCE(i.stale_days,    cd.stale_days)    AS stale_days,
       -- On cooldown: worn too recently to come round again (laundry, rest).
       --
       -- The zero guard is load-bearing. A fit logged for a future date makes
       -- the elapsed time negative, and 'negative < 0' is true, so without it
       -- every zero-cooldown item — watches, belts, jewellery, fragrances —
       -- gets blocked the moment tomorrow's outfit is logged. Zero means never
       -- unavailable, and that has to hold whatever the arithmetic says.
       CASE WHEN MAX(w.date) IS NOT NULL
             AND COALESCE(i.cooldown_days, cd.cooldown_days) > 0
             AND julianday('now') - julianday(MAX(w.date))
                 < COALESCE(i.cooldown_days, cd.cooldown_days)
            THEN 1 ELSE 0 END AS on_cooldown,
       -- Never logged. Distinct from stale: before any history exists every
       -- item is in this state, and reporting 175 things as "gone stale" on
       -- day one is noise that buries the real answer later.
       CASE WHEN MAX(w.date) IS NULL THEN 1 ELSE 0 END AS never_worn,
       -- Stale: worn once, then left long enough to be worth questioning.
       CASE WHEN i.status = 'active'
             AND MAX(w.date) IS NOT NULL
             AND julianday('now') - julianday(MAX(w.date))
                 > COALESCE(i.stale_days, cd.stale_days)
            THEN 1 ELSE 0 END AS is_stale
FROM   items i
JOIN   category_defaults cd ON cd.category = i.category
LEFT   JOIN worn_log w      ON w.item_id  = i.id
GROUP  BY i.id;

-- Direction usage over the trailing fortnight, against target.
CREATE VIEW direction_health AS
SELECT d.id            AS direction_id,
       d.name,
       d.occasion,
       d.status,
       d.target_per_fortnight,
       (SELECT COUNT(*) FROM outfits o
         WHERE o.direction_id = d.id
           AND o.worn_on >= date('now','-14 days'))  AS wears_last_14d,
       (SELECT MAX(worn_on) FROM outfits o
         WHERE o.direction_id = d.id)                AS last_worn,
       (SELECT CAST(julianday('now') - julianday(MAX(worn_on)) AS INTEGER)
          FROM outfits o WHERE o.direction_id = d.id) AS days_since_worn
FROM   directions d
WHERE  d.status <> 'retired';
