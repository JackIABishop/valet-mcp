-- 0004: generalise the fitness-tracker category and fit role.
--
-- Older databases called these whoop_band and whoop. The rows move across
-- with their per-category timings intact; a database that never had the old
-- category is left alone, and the seed then adds wearable with its default.
INSERT OR IGNORE INTO category_defaults (category, cooldown_days, stale_days)
SELECT 'wearable', cooldown_days, stale_days
FROM   category_defaults WHERE category = 'whoop_band';

UPDATE items        SET category = 'wearable' WHERE category = 'whoop_band';
UPDATE outfit_items SET role     = 'wearable' WHERE role     = 'whoop';
DELETE FROM category_defaults WHERE category = 'whoop_band';
