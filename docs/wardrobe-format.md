# The wardrobe format

`valet import` reads, and `valet export` writes, one JSON document holding a
whole wardrobe. [`examples/demo-wardrobe.json`](../examples/demo-wardrobe.json)
is a complete example. Unknown fields are rejected, so a typo fails loudly
instead of importing nothing.

Import only works on a database with no wardrobe in it, and it is all or
nothing: one bad line and nothing is written.

```jsonc
{
  "valet": 1,                     // format version, required
  "settings":    { … },           // optional
  "categories":  [ … ],           // optional
  "style_brief": [ … ],           // optional, but the assistant needs one
  "directions":  [ … ],           // optional
  "items":       [ … ],           // required, may be empty
  "outfits":     [ … ]            // optional
}
```

## settings

Any of the keys `valet config list` shows:

| Key | Value |
|---|---|
| `instructions` | What the assistant reads when it connects. Name the owner here, and say where to check the weather. |
| `fit.date_format` | `iso` (default), `dmy` or `mdy` |
| `fit.labels` | JSON object renaming fit card roles, e.g. `{"wearable": "Tracker"}` |

## categories

Override how a category rotates. Categories you leave out keep their
defaults.

```json
{ "category": "top", "cooldown_days": 3, "stale_days": 45 }
```

- `cooldown_days`: how long after wearing an item is physically unavailable
  (in the wash). Zero for things that never are: watches, belts, fragrance.
- `stale_days`: unworn for longer than this and it appears in rotation
  reviews.

The categories are `top`, `bottom`, `shorts`, `outerwear`, `suit`,
`footwear`, `sock`, `tie`, `belt`, `watch`, `wearable`, `sunglasses`,
`glasses`, `jewellery`, `headwear`, `bag`, `glove`, `fragrance` and `other`.

## style_brief

Your styling rules, as markdown sections. They are served to the assistant
whole, in `position` order.

```json
{ "slug": "palette", "title": "Palette", "position": 10, "body_md": "Cool, high contrast…" }
```

Keep one subject per section. When a rule changes, the assistant rewrites the
whole section with `update_style_brief`, and the old text is kept but no longer
served.

## directions

Named looks to rotate between, with an optional fortnightly target.

```json
{
  "name": "Office 1 — Oxford + tailored trousers + loafers",
  "description": "The default office fit.",
  "occasion": "office",
  "target_per_fortnight": 2.5,
  "status": "active"
}
```

`status` is `active`, `under-review` or `retired`. A retired direction stays
on record so it is never suggested again.

## items

| Field | Values |
|---|---|
| `ref` | **Required.** Any string unique in the document; outfits point at it |
| `name` | **Required** |
| `category` | **Required.** One of the categories above |
| `subcategory` | Free text: shirt, polo, loafer… |
| `colour_temp` | `warm`, `cool` or `neutral`. Set it: tone pairing depends on it |
| `colour` | Free text: charcoal, oatmeal… |
| `formality` | `casual`, `smart-casual`, `office` or `formal` |
| `season` | `summer`, `winter`, `transitional` or `all-season` |
| `status` | `active` (default), `holiday-only`, `wishlist`, `donated` or `retired` |
| `location` | `wardrobe` (default) or `storage` |
| `brand`, `size` | Free text |
| `notes` | Rules for this one piece, e.g. "never tucked". The assistant treats them as hard rules |
| `cooldown_days`, `stale_days` | Override the category for this piece |
| `acquired_on` | `YYYY-MM-DD` |
| `image_url` | Shown in the web UI |

## outfits

One entry per outfit. A date may have several (an office fit and an
evening fit); they are exported in the order they were logged.

```json
{
  "worn_on": "2026-01-06",
  "title": "Office + client lunch",
  "description": "Charcoal on charcoal with the collar doing the work.",
  "occasion": "office",
  "direction": "Office 2 — Crewneck over oxford",
  "weather": { "emoji": "🌧️", "temp_c": 6, "low_c": 2, "rain_pct": 70, "conditions": "Rain", "uv_index": 1 },
  "spf_note": "",
  "extras_note": "Umbrella",
  "rating": 4,
  "notes": "Not shown on the fit card",
  "pieces": [
    { "item": "white-oxford", "role": "top" },
    { "item": "steel-watch", "role": "watch", "detail": "black strap" }
  ]
}
```

`occasion` is `office`, `casual`, `date-night`, `holiday`, `formal`, `gym`,
`travel` or `other`. `direction` must match a direction's name in the same
document. A `role` places the piece on the fit card:

> spf, socks, top, trousers, shorts, layer, tie, belt, shoes, watch, wearable,
> ring, bracelet, bag, headwear, sunglasses, glasses, extras, fragrance

A role can appear more than once, such as a knit and a coat both as `layer`.
