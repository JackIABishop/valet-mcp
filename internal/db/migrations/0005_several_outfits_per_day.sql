-- 0005: allow more than one outfit per day.
--
-- An office fit and an evening fit share a date, so worn_on stops being unique.
-- Only the index changes: every outfit and its items stay as they are.
DROP INDEX IF EXISTS idx_outfits_worn_on;
CREATE INDEX idx_outfits_worn_on ON outfits(worn_on);

-- wear_count now counts the days a piece was worn rather than the outfits it
-- was in, so one worn under both of a day's outfits is not counted twice.
DROP VIEW IF EXISTS item_availability;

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
       -- Days worn, not outfits: a raincoat over both the office fit and the
       -- evening fit is one wear, not two.
       COUNT(DISTINCT w.date) AS wear_count,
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
       -- item is in this state, and reporting the whole wardrobe as "gone stale" on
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
