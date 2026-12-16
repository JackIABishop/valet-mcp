package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/fit"
)

// DefaultInstructions sit in front of the assistant at connection time, before
// it calls anything. They are deliberately short: the full rules live in the
// style brief, and repeating them here would create a second copy to drift.
//
// An owner replaces them with `valet config set instructions`, which is the
// place for anything personal: a name, where to check the weather, what to do
// once a fit is confirmed.
const DefaultInstructions = `Valet holds the user's wardrobe and what they have worn. You supply the
styling judgement; nothing here picks outfits for you.

Call get_style_brief first, every time, before building any fit. It returns
every styling rule in full. There is no pagination: if a rule is not in what
you received, it does not exist.

Then call get_wardrobe for what they own and get_rotation_state for what has
gone stale. Valet does not store the weather: look it up if the brief asks for
it.

Never recommend an item marked on_cooldown — it was worn too recently and is
in the wash. If nothing else works, say so rather than quietly ignoring it.

When the user confirms a fit, record it with log_outfit.`

// itemCategories is the category vocabulary, shared by every tool schema that
// accepts one so they cannot drift apart.
var itemCategories = []string{
	"top", "bottom", "shorts", "outerwear", "suit", "footwear", "sock", "tie",
	"belt", "watch", "wearable", "sunglasses", "glasses", "jewellery", "headwear",
	"bag", "glove", "fragrance", "other",
}

// Output schemas for the read tools that return structured results. They
// describe the JSON the tools already produce, so a client can use the result
// directly; additional properties are allowed so a new field is not a
// breaking change.
var (
	intSchema    = map[string]any{"type": "integer"}
	stringSchema = map[string]any{"type": "string"}
	boolSchema   = map[string]any{"type": "boolean"}

	itemSchema = objectSchema(map[string]any{
		"id":              intSchema,
		"name":            stringSchema,
		"category":        stringSchema,
		"subcategory":     stringSchema,
		"colour_temp":     stringSchema,
		"colour":          stringSchema,
		"formality":       stringSchema,
		"season":          stringSchema,
		"status":          stringSchema,
		"location":        stringSchema,
		"brand":           stringSchema,
		"size":            stringSchema,
		"notes":           stringSchema,
		"wear_count":      intSchema,
		"last_worn":       stringSchema,
		"days_since_worn": intSchema,
		"on_cooldown":     boolSchema,
		"cooldown_days":   intSchema,
		"is_stale":        boolSchema,
		"never_worn":      boolSchema,
	}, "id", "name", "category", "status", "location", "wear_count")

	directionSchema = objectSchema(map[string]any{
		"name":                 stringSchema,
		"occasion":             stringSchema,
		"status":               stringSchema,
		"target_per_fortnight": map[string]any{"type": "number"},
		"wears_last_14_days":   intSchema,
		"last_worn":            stringSchema,
		"days_since_worn":      intSchema,
	}, "name", "status", "wears_last_14_days")

	outfitSchema = objectSchema(map[string]any{
		"id":          intSchema,
		"worn_on":     stringSchema,
		"title":       stringSchema,
		"description": stringSchema,
		"occasion":    stringSchema,
		"direction":   stringSchema,
		"weather":     map[string]any{"type": "object"},
		"rating":      intSchema,
		"notes":       stringSchema,
		"items": arrayOf(objectSchema(map[string]any{
			"item_id": intSchema,
			"name":    stringSchema,
			"role":    stringSchema,
			"detail":  stringSchema,
		}, "role")),
	}, "id", "worn_on", "occasion", "items")
)

func objectSchema(properties map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func arrayOf(items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items}
}

// WardrobeTools returns the tool set backed by conn.
func WardrobeTools(conn *sql.DB) []Tool {
	return []Tool{
		styleBriefTool(conn),
		wardrobeTool(conn),
		rotationStateTool(conn),
		logOutfitTool(conn),
		addItemTool(conn),
		updateItemsTool(conn),
		outfitHistoryTool(conn),
		updateStyleBriefTool(conn),
		moveItemsTool(conn),
		changeoverTool(conn),
	}
}

func styleBriefTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "get_style_brief",
		Title:       "Get style brief",
		Annotations: Annotations{ReadOnly: true},
		Description: "Return the user's complete styling rules: palette, weather " +
			"rules, colour tone pairing, rotation preferences, the fit output format " +
			"and anything else they have written down. " +
			"Call this FIRST in any styling conversation, before get_wardrobe. " +
			"Returns everything in one call — no pagination, nothing withheld — so " +
			"a rule absent from the response does not exist. Takes no arguments.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handle: func(ctx context.Context, _ json.RawMessage) (string, error) {
			brief, err := db.StyleBrief(ctx, conn)
			if err != nil {
				return "", fmt.Errorf("could not read the style brief: %w", err)
			}
			return brief, nil
		},
	}
}

func wardrobeTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "get_wardrobe",
		Title:       "Get wardrobe",
		Annotations: Annotations{ReadOnly: true},
		OutputSchema: objectSchema(map[string]any{
			"count": intSchema,
			"items": arrayOf(itemSchema),
		}, "count", "items"),
		Description: "Return the user's wardrobe items with rotation state attached. " +
			"Every item carries last_worn, wear_count, on_cooldown, is_stale, its " +
			"location (wardrobe or storage) and its own styling notes. " +
			"All filters are optional and combine. Defaults to active items only. " +
			"An item with on_cooldown true was worn too recently to come round " +
			"again and must not be recommended. An item in storage may still be " +
			"recommended, but say so, since it has to be fetched.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"category": map[string]any{
					"type":        "string",
					"description": strings.Join(itemCategories, ", "),
				},
				"colour_temp": map[string]any{
					"type": "string",
					"enum": []string{"warm", "cool", "neutral"},
				},
				"formality": map[string]any{
					"type": "string",
					"enum": []string{"casual", "smart-casual", "office", "formal"},
				},
				"season": map[string]any{
					"type":        "string",
					"enum":        []string{"summer", "winter", "transitional", "all-season"},
					"description": "Matches the season given plus all-season pieces.",
				},
				"status": map[string]any{
					"type":        "string",
					"enum":        []string{"active", "holiday-only", "wishlist", "donated", "retired"},
					"description": "Defaults to active. Use wishlist to see what they want to buy.",
				},
				"location": map[string]any{
					"type": "string",
					"enum": []string{"wardrobe", "storage"},
				},
				"exclude_on_cooldown": map[string]any{
					"type":        "boolean",
					"description": "Drop items worn too recently to repeat. Useful when building a fit.",
				},
				"not_worn_since": map[string]any{
					"type":        "string",
					"description": "ISO date (YYYY-MM-DD). Returns items not worn since then, including never-worn items.",
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				Category          string `json:"category"`
				ColourTemp        string `json:"colour_temp"`
				Formality         string `json:"formality"`
				Season            string `json:"season"`
				Status            string `json:"status"`
				Location          string `json:"location"`
				ExcludeOnCooldown bool   `json:"exclude_on_cooldown"`
				NotWornSince      string `json:"not_worn_since"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			items, err := db.ListItems(ctx, conn, db.ItemFilter{
				Category:          in.Category,
				ColourTemp:        in.ColourTemp,
				Formality:         in.Formality,
				Season:            in.Season,
				Status:            in.Status,
				Location:          in.Location,
				ExcludeOnCooldown: in.ExcludeOnCooldown,
				NotWornSince:      in.NotWornSince,
			})
			if err != nil {
				return "", fmt.Errorf("could not read the wardrobe: %w", err)
			}

			if items == nil {
				items = []db.Item{} // the output schema promises an array, never null
			}
			return encodeResult(map[string]any{
				"count": len(items),
				"items": items,
			})
		},
	}
}

func rotationStateTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "get_rotation_state",
		Title:       "Get rotation state",
		Annotations: Annotations{ReadOnly: true},
		OutputSchema: objectSchema(map[string]any{
			"threshold_days":   intSchema,
			"stale_count":      intSchema,
			"stale_items":      arrayOf(itemSchema),
			"never_worn_count": intSchema,
			"never_worn_items": arrayOf(itemSchema),
			"directions":       arrayOf(directionSchema),
		}, "stale_items", "never_worn_items", "directions"),
		Description: "Return what has gone stale and which fit directions are " +
			"under-used. Two parts: items unworn beyond their category's threshold, " +
			"and each direction's wears in the last fortnight against target. " +
			"Items never logged are returned separately from stale ones: until wear " +
			"history builds up everything is unworn, and mixing the two would bury " +
			"the real answer. " +
			"Call this when building a fit, and when the user asks what they have not worn. " +
			"Set threshold_days to override the per-category staleness rule — use " +
			"180 for a wardrobe clear-out.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"threshold_days": map[string]any{
					"type":        "integer",
					"description": "Override staleness: return items not worn in this many days. Omit to use each category's own threshold.",
					"minimum":     1,
				},
				"category": map[string]any{
					"type":        "string",
					"description": "Limit the stale list to one category.",
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				ThresholdDays int    `json:"threshold_days"`
				Category      string `json:"category"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			filter := db.ItemFilter{Category: in.Category, ThresholdDays: in.ThresholdDays}
			items, err := db.ListItems(ctx, conn, filter)
			if err != nil {
				return "", fmt.Errorf("could not read rotation state: %w", err)
			}

			// Without an explicit threshold, fall back to each category's own
			// staleness rule rather than inventing a single number that suits
			// neither ties nor office tops.
			//
			// Never-worn items are reported separately. Before any history
			// exists everything is in that state, and folding it into "stale"
			// would bury the real answer under the whole wardrobe.
			stale := make([]db.Item, 0, len(items))
			neverWorn := make([]db.Item, 0)
			for _, it := range items {
				switch {
				case it.NeverWorn:
					neverWorn = append(neverWorn, it)
				case in.ThresholdDays > 0 || it.IsStale:
					stale = append(stale, it)
				}
			}

			directions, err := db.ListDirectionHealth(ctx, conn)
			if err != nil {
				return "", fmt.Errorf("could not read direction health: %w", err)
			}

			if directions == nil {
				directions = []db.DirectionHealth{}
			}
			return encodeResult(map[string]any{
				"threshold_days":   in.ThresholdDays,
				"stale_count":      len(stale),
				"stale_items":      stale,
				"never_worn_count": len(neverWorn),
				"never_worn_items": neverWorn,
				"directions":       directions,
			})
		},
	}
}

// decodeArgs tolerates a missing arguments object: a tool with only optional
// parameters should be callable with none.
func decodeArgs(args json.RawMessage, into any) error {
	if len(args) == 0 || string(args) == "null" {
		return nil
	}
	if err := json.Unmarshal(args, into); err != nil {
		return fmt.Errorf("could not read the arguments: %w", err)
	}
	return nil
}

func encodeResult(v any) (string, error) {
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("could not encode the result: %w", err)
	}
	return string(out), nil
}

// fitFormat reads the owner's fit card settings. Bad values are reported
// rather than ignored, so a typo in `valet config` shows up on the next log.
func fitFormat(ctx context.Context, conn *sql.DB) (fit.Format, error) {
	var f fit.Format

	name, _, err := db.GetSetting(ctx, conn, db.SettingFitDateFormat)
	if err != nil {
		return f, err
	}
	if f.DateLayout, err = fit.DateLayout(name); err != nil {
		return f, fmt.Errorf("setting %s: %w", db.SettingFitDateFormat, err)
	}

	labels, ok, err := db.GetSetting(ctx, conn, db.SettingFitLabels)
	if err != nil {
		return f, err
	}
	if ok {
		if err := json.Unmarshal([]byte(labels), &f.Labels); err != nil {
			return f, fmt.Errorf("setting %s must be a JSON object of role to label: %w", db.SettingFitLabels, err)
		}
	}
	return f, nil
}

func logOutfitTool(conn *sql.DB) Tool {
	return Tool{
		Name:  "log_outfit",
		Title: "Log outfit",
		// Correcting an outfit replaces its record, so it is destructive. It is
		// not idempotent: with add_another, the same call twice logs two outfits.
		Annotations: Annotations{Destructive: true},
		Description: "Record what the user wore on a date, and return it as a fit " +
			"card: markdown to keep in notes, plus a title, body and date ready for " +
			"a to-do or journal app. " +
			"Call this when the user confirms a fit. A swap made before they confirm " +
			"is just conversation and should not be logged. " +
			"A day can hold more than one outfit (office, then evening). " +
			"To add a further outfit for a date that already has one, set add_another. " +
			"To correct a logged outfit, pass its outfit_id (from get_outfit_history or " +
			"an earlier log_outfit result): only that outfit changes, and it keeps its id. " +
			"With neither, a date with no outfit gets a new one and a date with exactly " +
			"one is corrected, so re-logging a single-outfit day when they change their " +
			"mind still works; a date with several is refused until you say which. " +
			"Identify items by item_id from get_wardrobe where possible; names are " +
			"accepted but an ambiguous one is rejected rather than guessed at.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"worn_on", "items"},
			"properties": map[string]any{
				"worn_on": map[string]any{
					"type":        "string",
					"description": "Date worn, YYYY-MM-DD.",
				},
				"add_another": map[string]any{
					"type":        "boolean",
					"description": "Add this as a further outfit for the date, leaving any already logged untouched. For an evening fit after the office one.",
				},
				"outfit_id": map[string]any{
					"type":        "integer",
					"description": "Correct this logged outfit, and only it. Must be logged for worn_on. Not with add_another.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": `Short fit title, e.g. "Office + Haircut".`,
				},
				"description": map[string]any{
					"type":        "string",
					"description": "The one-line style description. It does all the explaining; do not justify individual pieces.",
				},
				"occasion": map[string]any{
					"type": "string",
					"enum": []string{"office", "casual", "date-night", "holiday", "formal", "gym", "travel", "other"},
				},
				"direction": map[string]any{
					"type":        "string",
					"description": "Fit direction name, if this was one of them.",
				},
				"items": map[string]any{
					"type":        "array",
					"description": "The pieces worn. At least one.",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"role"},
						"properties": map[string]any{
							"item_id": map[string]any{"type": "integer", "description": "Preferred. From get_wardrobe."},
							"name":    map[string]any{"type": "string", "description": "Used only when item_id is unknown."},
							"role":    map[string]any{"type": "string", "enum": fit.Roles()},
							"detail":  map[string]any{"type": "string", "description": `Variation worn, e.g. "black/tan NATO".`},
						},
					},
				},
				"weather": map[string]any{
					"type":        "object",
					"description": "The forecast as it stood. Cached, never re-fetched.",
					"properties": map[string]any{
						"emoji":      map[string]any{"type": "string"},
						"temp_c":     map[string]any{"type": "number"},
						"low_c":      map[string]any{"type": "number"},
						"rain_pct":   map[string]any{"type": "integer"},
						"conditions": map[string]any{"type": "string"},
						"uv_index":   map[string]any{"type": "integer"},
					},
				},
				"spf_note":    map[string]any{"type": "string", "description": "SPF line, when UV warrants it."},
				"extras_note": map[string]any{"type": "string", "description": `Extras line, e.g. "Umbrella — worth having despite the wind".`},
				"notes":       map[string]any{"type": "string", "description": "Anything worth remembering about the day. Not rendered."},
				"rating":      map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				WornOn      string          `json:"worn_on"`
				Title       string          `json:"title"`
				Description string          `json:"description"`
				Occasion    string          `json:"occasion"`
				Direction   string          `json:"direction"`
				Items       []db.OutfitItem `json:"items"`
				Weather     db.Weather      `json:"weather"`
				SPFNote     string          `json:"spf_note"`
				ExtrasNote  string          `json:"extras_note"`
				Notes       string          `json:"notes"`
				Rating      *int            `json:"rating"`
				AddAnother  bool            `json:"add_another"`
				OutfitID    int64           `json:"outfit_id"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			for _, it := range in.Items {
				if !fit.KnownRole(it.Role) {
					return "", fmt.Errorf("%q is not a role on the fit card; valid roles are: %s",
						it.Role, strings.Join(fit.Roles(), ", "))
				}
			}

			worn, err := time.Parse("2006-01-02", in.WornOn)
			if err != nil {
				return "", fmt.Errorf("worn_on must be YYYY-MM-DD, got %q", in.WornOn)
			}

			logged, resolved, err := db.LogOutfitFrom(ctx, conn, db.OutfitInput{
				WornOn: in.WornOn, Title: in.Title, Description: in.Description,
				Occasion: in.Occasion, Direction: in.Direction, Weather: in.Weather,
				SPFNote: in.SPFNote, ExtrasNote: in.ExtrasNote, Notes: in.Notes,
				Rating: in.Rating, Items: in.Items,
				AddAnother: in.AddAnother, OutfitID: in.OutfitID,
			}, "mcp")
			if err != nil {
				return "", fmt.Errorf("could not log the outfit: %w", err)
			}

			lines := make([]fit.Line, 0, len(resolved)+2)
			var fromStorage []string
			for _, r := range resolved {
				lines = append(lines, fit.Line{Role: r.Role, Value: r.Name, Detail: r.Detail})
				if r.Location == "storage" {
					fromStorage = append(fromStorage, r.Name)
				}
			}
			if in.SPFNote != "" {
				lines = append(lines, fit.Line{Role: "spf", Value: in.SPFNote})
			}
			if in.ExtrasNote != "" {
				lines = append(lines, fit.Line{Role: "extras", Value: in.ExtrasNote})
			}

			format, err := fitFormat(ctx, conn)
			if err != nil {
				return "", err
			}
			f := fit.Fit{
				Date:         worn,
				WeatherEmoji: in.Weather.Emoji,
				Title:        in.Title,
				Description:  in.Description,
				Lines:        lines,
				Format:       format,
			}

			return encodeResult(map[string]any{
				"outfit_id": logged.OutfitID,
				"logged_on": in.WornOn,
				// created or corrected, and the day's other outfits, so a
				// correction that hit the wrong outfit is visible at once.
				"action":              map[string]string{"create": "created", "update": "corrected"}[logged.Action],
				"other_outfits_today": logged.SameDay,
				"markdown":            f.Render(),
				"task": map[string]any{
					"title": f.Heading(),
					"notes": f.Body(),
					"when":  f.When(),
				},
				"items_from_storage": fromStorage,
			})
		},
	}
}

func addItemTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "add_item",
		Title:       "Add item",
		Annotations: Annotations{},
		Description: "Add a piece to the user's wardrobe, or record something they want " +
			"to buy. Use status 'wishlist' for the latter. " +
			"Owning a piece and wanting another of it is not a contradiction — a " +
			"trial-size fragrance with a full bottle wanted, or a tee owned in one " +
			"colourway with more wanted — so a wishlist entry may share a name with " +
			"something already owned. " +
			"Set colour_temp whenever the colour is clear: warm/cool clashing is the " +
			"one hard styling rule and it cannot be checked without it.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"name", "category"},
			"properties": map[string]any{
				"name":     map[string]any{"type": "string"},
				"category": map[string]any{"type": "string", "enum": itemCategories},
				"subcategory": map[string]any{
					"type":        "string",
					"description": "shirt, polo, crewneck, trousers, loafer, and so on.",
				},
				"colour_temp": map[string]any{"type": "string", "enum": []string{"warm", "cool", "neutral"}},
				"colour":      map[string]any{"type": "string", "description": `The shade, e.g. "charcoal".`},
				"formality":   map[string]any{"type": "string", "enum": []string{"casual", "smart-casual", "office", "formal"}},
				"season":      map[string]any{"type": "string", "enum": []string{"summer", "winter", "transitional", "all-season"}},
				"status": map[string]any{
					"type":        "string",
					"enum":        []string{"active", "holiday-only", "wishlist", "donated", "retired"},
					"description": "Defaults to active.",
				},
				"location": map[string]any{
					"type":        "string",
					"enum":        []string{"wardrobe", "storage"},
					"description": "Defaults to wardrobe.",
				},
				"brand": map[string]any{"type": "string"},
				"size":  map[string]any{"type": "string"},
				"notes": map[string]any{
					"type":        "string",
					"description": `Styling rules belonging to this piece, e.g. "never tucked". These are treated as hard rules for the item.`,
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in db.NewItem
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			id, err := db.AddItem(ctx, conn, in)
			if err != nil {
				return "", fmt.Errorf("could not add the item: %w", err)
			}

			return encodeResult(map[string]any{
				"item_id": id,
				"name":    in.Name,
				"added":   true,
			})
		},
	}
}

func updateItemsTool(conn *sql.DB) Tool {
	return Tool{
		Name:  "update_items",
		Title: "Update items",
		// Overwrites field values, though every previous value is logged.
		Annotations: Annotations{Destructive: true, Idempotent: true},
		Description: "Change fields on one or more wardrobe items. Every supplied " +
			"field is applied to every listed item, so this handles both a single " +
			"correction and a bulk pass — setting the season on forty items at once, " +
			"or moving a category into storage for the winter. " +
			"Use it to retire a piece (status 'donated'), move one between wardrobe " +
			"and storage, fix a size, or fill in a missing colour temperature. " +
			"Omitted fields are left alone; a field set to an empty string is cleared. " +
			"Returns exactly what changed, per item, with previous values.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"item_ids"},
			"properties": map[string]any{
				"item_ids": map[string]any{
					"type":        "array",
					"description": "Ids from get_wardrobe. All listed items receive the same change.",
					"items":       map[string]any{"type": "integer"},
					"minItems":    1,
				},
				"name":        map[string]any{"type": "string"},
				"category":    map[string]any{"type": "string", "enum": itemCategories},
				"subcategory": map[string]any{"type": "string"},
				"colour_temp": map[string]any{"type": "string", "enum": []string{"warm", "cool", "neutral"}},
				"colour":      map[string]any{"type": "string"},
				"formality":   map[string]any{"type": "string", "enum": []string{"casual", "smart-casual", "office", "formal"}},
				"season":      map[string]any{"type": "string", "enum": []string{"summer", "winter", "transitional", "all-season"}},
				"status":      map[string]any{"type": "string", "enum": []string{"active", "holiday-only", "wishlist", "donated", "retired"}},
				"location":    map[string]any{"type": "string", "enum": []string{"wardrobe", "storage"}},
				"brand":       map[string]any{"type": "string"},
				"size":        map[string]any{"type": "string"},
				"notes":       map[string]any{"type": "string"},
				"cooldown_days": map[string]any{
					"type":        "integer",
					"description": "Override the category default for how long after wearing this may be recommended again.",
					"minimum":     0,
				},
				"stale_days": map[string]any{
					"type":        "integer",
					"description": "Override the category default for how long unworn before it is flagged.",
					"minimum":     1,
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				ItemIDs []int64 `json:"item_ids"`
				db.ItemUpdate
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			changes, err := db.UpdateItems(ctx, conn, in.ItemIDs, in.ItemUpdate)
			if err != nil {
				return "", fmt.Errorf("could not update: %w", err)
			}

			changed := 0
			for _, c := range changes {
				changed += len(c)
			}

			return encodeResult(map[string]any{
				"items_requested": len(in.ItemIDs),
				"items_changed":   len(changes),
				"fields_changed":  changed,
				"changes":         changes,
			})
		},
	}
}

func outfitHistoryTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "get_outfit_history",
		Title:       "Get outfit history",
		Annotations: Annotations{ReadOnly: true},
		OutputSchema: objectSchema(map[string]any{
			"count":   intSchema,
			"outfits": arrayOf(outfitSchema),
		}, "count", "outfits"),
		Description: "Return outfits the user has already worn, newest first, with the " +
			"pieces in each and the weather as it was forecast at the time. " +
			"Use it for questions like 'what did I wear to the last client thing?' or " +
			"'what have I worn this week?'. " +
			"The weather is a cached snapshot, never refreshed — it records what the " +
			"fit was built for, not how the day turned out.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from":     map[string]any{"type": "string", "description": "Earliest date, YYYY-MM-DD."},
				"to":       map[string]any{"type": "string", "description": "Latest date, YYYY-MM-DD."},
				"occasion": map[string]any{"type": "string", "enum": []string{"office", "casual", "date-night", "holiday", "formal", "gym", "travel", "other"}},
				"limit":    map[string]any{"type": "integer", "description": "Maximum outfits to return. Defaults to 30.", "minimum": 1},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				From     string `json:"from"`
				To       string `json:"to"`
				Occasion string `json:"occasion"`
				Limit    int    `json:"limit"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			outfits, err := db.ListOutfits(ctx, conn, in.From, in.To, in.Occasion, in.Limit)
			if err != nil {
				return "", fmt.Errorf("could not read outfit history: %w", err)
			}

			if outfits == nil {
				outfits = []db.LoggedOutfit{}
			}
			return encodeResult(map[string]any{
				"count":   len(outfits),
				"outfits": outfits,
			})
		},
	}
}

func updateStyleBriefTool(conn *sql.DB) Tool {
	return Tool{
		Name:  "update_style_brief",
		Title: "Update style brief",
		// Supersedes rather than deletes: the old text stays on record.
		Annotations: Annotations{},
		Description: "Rewrite one section of the user's styling rules. " +
			"The section slug is printed under each heading in get_style_brief. " +
			"Supply the section's complete new text: it supersedes the previous " +
			"version rather than being appended to, which is how a correction " +
			"replaces a rule instead of leaving both in play. The old text stays on " +
			"record but stops being served. " +
			"Use it when the user changes a rule, not to record a one-off exception. " +
			"A note explaining why is required.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"slug", "body_md", "note"},
			"properties": map[string]any{
				"slug": map[string]any{
					"type":        "string",
					"description": "Section to rewrite, e.g. sunglasses, weather, colour-tone. Shown under each heading in get_style_brief.",
				},
				"body_md": map[string]any{
					"type":        "string",
					"description": "The section's complete new text in markdown. Not a patch — whatever is sent becomes the whole section.",
				},
				"note": map[string]any{
					"type":        "string",
					"description": "Why the rule changed. Recorded against the version.",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Only needed to create a new section, or to rename an existing one.",
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				Slug   string `json:"slug"`
				Title  string `json:"title"`
				BodyMD string `json:"body_md"`
				Note   string `json:"note"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			versionID, created, err := db.UpdateStyleBrief(ctx, conn, in.Slug, in.Title, in.BodyMD, in.Note)
			if err != nil {
				return "", fmt.Errorf("could not update the style brief: %w", err)
			}

			action := "updated"
			if created {
				action = "created"
			}
			return encodeResult(map[string]any{
				"section":    in.Slug,
				"action":     action,
				"version_id": versionID,
				"note":       in.Note,
			})
		},
	}
}

func moveItemsTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "move_items",
		Title:       "Move items",
		Annotations: Annotations{Idempotent: true},
		Description: "Move items between the main wardrobe and the storage wardrobe. " +
			"Storage is somewhere in the house the off-season pieces go — " +
			"reachable, just not to hand. " +
			"Select either by explicit item_ids, or by filter to move a whole " +
			"category or season at once. Use get_changeover_plan first if you want " +
			"to know what should move.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"to"},
			"properties": map[string]any{
				"to": map[string]any{
					"type": "string",
					"enum": []string{"wardrobe", "storage"},
				},
				"item_ids": map[string]any{
					"type":        "array",
					"description": "Explicit items to move. Takes precedence over the filters.",
					"items":       map[string]any{"type": "integer"},
				},
				"category": map[string]any{
					"type":        "string",
					"enum":        itemCategories,
					"description": "Move everything in this category. Combine with season to narrow it.",
				},
				"season": map[string]any{
					"type":        "string",
					"enum":        []string{"summer", "winter", "transitional", "all-season"},
					"description": "Move everything for this season. Note that all-season pieces match any season and rarely want moving.",
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				To       string  `json:"to"`
				ItemIDs  []int64 `json:"item_ids"`
				Category string  `json:"category"`
				Season   string  `json:"season"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}
			if in.To != "wardrobe" && in.To != "storage" {
				return "", fmt.Errorf(`"to" must be wardrobe or storage, got %q`, in.To)
			}

			ids := in.ItemIDs
			if len(ids) == 0 {
				if in.Category == "" && in.Season == "" {
					return "", fmt.Errorf("give item_ids, or a category or season to move")
				}
				// The opposite location is the only sensible source: moving
				// something to where it already is does nothing.
				from := "wardrobe"
				if in.To == "wardrobe" {
					from = "storage"
				}
				matched, err := db.ListItems(ctx, conn, db.ItemFilter{
					Category: in.Category, Season: in.Season, Location: from,
				})
				if err != nil {
					return "", fmt.Errorf("could not find items to move: %w", err)
				}
				for _, it := range matched {
					ids = append(ids, it.ID)
				}
			}

			if len(ids) == 0 {
				return encodeResult(map[string]any{
					"moved": 0,
					"note":  "nothing matched — those items are already where you asked for them",
				})
			}

			changes, err := db.UpdateItems(ctx, conn, ids, db.ItemUpdate{Location: &in.To})
			if err != nil {
				return "", fmt.Errorf("could not move the items: %w", err)
			}

			return encodeResult(map[string]any{
				"moved":    len(changes),
				"to":       in.To,
				"item_ids": ids,
			})
		},
	}
}

func changeoverTool(conn *sql.DB) Tool {
	return Tool{
		Name:        "get_changeover_plan",
		Title:       "Get changeover plan",
		Annotations: Annotations{ReadOnly: true},
		Description: "Work out the twice-yearly wardrobe swap for a season: what " +
			"is in the main wardrobe that belongs in storage, and what is in storage " +
			"that should come out. " +
			"All-season and transitional pieces stay put. " +
			"Check items_with_no_stated_season in the result before acting on it — " +
			"the plan is only as good as the season data, and after a bulk import " +
			"much of it can be a placeholder rather than something the user stated.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"season"},
			"properties": map[string]any{
				"season": map[string]any{
					"type":        "string",
					"enum":        []string{"summer", "winter", "transitional"},
					"description": "The season now starting.",
				},
			},
		},
		Handle: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct {
				Season string `json:"season"`
			}
			if err := decodeArgs(args, &in); err != nil {
				return "", err
			}

			plan, err := db.PlanChangeover(ctx, conn, in.Season)
			if err != nil {
				return "", fmt.Errorf("could not plan the changeover: %w", err)
			}
			return encodeResult(plan)
		},
	}
}

// ReadOnly keeps only the tools annotated read-only. The rest are removed
// from discovery and dispatch alike, so a client that ignores annotations
// still cannot call them.
func ReadOnly(tools []Tool) []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if t.Annotations.ReadOnly {
			out = append(out, t)
		}
	}
	return out
}
