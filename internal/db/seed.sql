-- Reference data. Safe to re-run: every insert is idempotent.

-- ---------------------------------------------------------------------------
-- Per-category rotation behaviour.
--
-- cooldown_days — how long a worn item is genuinely unavailable: in the wash,
--   or needing to dry out. It is NOT a styling opinion. Rotation is the
--   assistant's judgement, made with last_worn and wear_count, which every
--   item carries anyway. A watch that complements the fit should be worn, so
--   watches, ties, belts, jewellery, bags and fragrances sit at zero.
-- stale_days — unworn for longer than this and it surfaces in a rotation
--   review. Set long for occasion pieces so a clear-out question stays useful.
INSERT OR IGNORE INTO category_defaults (category, cooldown_days, stale_days) VALUES
    -- Worn next to the skin: in the wash.
    ('top',         3,   45),
    ('bottom',      3,   45),
    ('shorts',      3,   90),
    ('sock',        7,  120),
    ('suit',        7,  180),
    -- Leather needs a day to dry out. One day, so it never blocks a good fit
    -- for long.
    ('footwear',    1,   60),
    -- Everything below is always available. Repeating one is a style call,
    -- not an availability problem.
    ('outerwear',   0,   90),
    ('tie',         0,  180),
    ('belt',        0,   90),
    ('watch',       0,   45),
    ('wearable',    0,   60),
    ('sunglasses',  0,   60),
    ('glasses',     0,   60),
    ('jewellery',   0,  120),
    ('headwear',    0,  120),
    ('bag',         0,   90),
    ('glove',       0,  120),
    ('fragrance',   0,   60),
    ('other',       0,   90);

-- Fit directions are personal, so none are seeded. Add your own with
-- `valet import`, or start from the demo with `valet demo`.
