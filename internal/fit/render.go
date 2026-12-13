// Package fit renders a logged outfit as a fit card: a short markdown record
// of what was worn.
//
// The shape is fixed — a weather emoji and title, a one-line description that
// does all the explaining, then three labelled sections — because fit cards
// are kept (in notes, a journal, a to-do app) and a format that drifts makes
// months of entries stop matching each other. What varies per owner is only
// the date format and the role labels, both set through Format.
package fit

import (
	"fmt"
	"strings"
	"time"
)

// section groups roles under one of the three headers in the fit card.
type section struct {
	header string
	roles  []role
}

type role struct {
	name  string
	emoji string
	label string
}

// layout is the running order of a fit card. A role with nothing against it is
// omitted rather than printed empty — the format has always allowed a fit with
// no layer or no sunglasses.
var layout = []section{
	{header: "CLOTHES", roles: []role{
		{"spf", "☀️", "SPF"},
		{"socks", "🧦", "Socks"},
		{"top", "👕", "Top"},
		{"trousers", "👖", "Trousers"},
		{"shorts", "👖", "Shorts"},
		{"layer", "🧥", "Layer"},
		{"tie", "👔", "Tie"},
		{"belt", "👔", "Belt"},
		{"shoes", "👞", "Shoes"},
	}},
	{header: "ACCESSORIES", roles: []role{
		{"watch", "⌚", "Watch"},
		{"wearable", "⌚", "Wearable"},
		{"ring", "💍", "Ring"},
		{"bracelet", "💍", "Bracelet"},
		{"bag", "👜", "Bag"},
		{"headwear", "🧢", "Headwear"},
	}},
	{header: "FINISHING", roles: []role{
		{"sunglasses", "🕶️", "Sunglasses"},
		{"glasses", "👓", "Glasses"},
		{"extras", "☔", "Extras"},
		{"fragrance", "🌺", "Fragrance"},
	}},
}

// Roles returns every role the renderer understands, for tool schemas and
// validation. Order matches the fit card.
func Roles() []string {
	var out []string
	for _, s := range layout {
		for _, r := range s.roles {
			out = append(out, r.name)
		}
	}
	return out
}

// KnownRole reports whether a role has a place in the layout.
func KnownRole(name string) bool {
	for _, s := range layout {
		for _, r := range s.roles {
			if r.name == name {
				return true
			}
		}
	}
	return false
}

// Format is the per-owner part of a fit card. The zero value is the default:
// ISO dates and the built-in labels.
type Format struct {
	// DateLayout is a Go time layout for the date line. Empty means ISO.
	DateLayout string
	// Labels renames roles, e.g. {"wearable": "Tracker"}. Unknown roles are
	// ignored.
	Labels map[string]string
}

// DateLayout turns a settings value ("iso", "dmy", "mdy") into a Go time
// layout. Empty means the default.
func DateLayout(name string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "iso":
		return "2006-01-02", nil
	case "dmy":
		return "02/01/2006", nil
	case "mdy":
		return "01/02/2006", nil
	default:
		return "", fmt.Errorf("unknown date format %q: use iso, dmy or mdy", name)
	}
}

// Line is one entry in a fit card.
type Line struct {
	Role   string
	Value  string // the item, or free text for spf and extras
	Detail string // the variation worn: "black/tan NATO", "70% rain, gusty"
}

// Fit is everything needed to render a fit card.
type Fit struct {
	Date         time.Time
	WeatherEmoji string
	Title        string
	Description  string
	Lines        []Line
	Format       Format
}

// Title renders the heading: "🌧️ September 4 — Office + Haircut".
//
// It doubles as a to-do or note title, which is why it is available
// separately from the body.
func (f Fit) Heading() string {
	date := fmt.Sprintf("%s %d", f.Date.Format("January"), f.Date.Day())

	var b strings.Builder
	if f.WeatherEmoji != "" {
		b.WriteString(f.WeatherEmoji + " ")
	}
	b.WriteString(date)
	if f.Title != "" {
		b.WriteString(" — " + f.Title)
	}
	return b.String()
}

// When renders the date line in the owner's format, ISO by default.
func (f Fit) When() string {
	layout := f.Format.DateLayout
	if layout == "" {
		layout = "2006-01-02"
	}
	return f.Date.Format(layout)
}

// Body renders everything below the heading, without the trailing When line.
// It is the note body when the heading is used as a title.
func (f Fit) Body() string {
	byRole := make(map[string][]Line)
	for _, l := range f.Lines {
		if strings.TrimSpace(l.Value) == "" {
			continue
		}
		byRole[l.Role] = append(byRole[l.Role], l)
	}

	var blocks []string
	if f.Description != "" {
		blocks = append(blocks, strings.TrimSpace(f.Description))
	}

	for _, s := range layout {
		var lines []string
		for _, r := range s.roles {
			for _, l := range byRole[r.name] {
				value := strings.TrimSpace(l.Value)
				if d := strings.TrimSpace(l.Detail); d != "" {
					value += " — " + d
				}
				label := r.label
				if custom := strings.TrimSpace(f.Format.Labels[r.name]); custom != "" {
					label = custom
				}
				lines = append(lines, fmt.Sprintf("%s %s: %s", r.emoji, label, value))
			}
		}
		if len(lines) == 0 {
			// A section with nothing in it is dropped entirely, rather than
			// leaving a bare header over empty space.
			continue
		}
		blocks = append(blocks, fmt.Sprintf("── %s ──\n%s", s.header, strings.Join(lines, "\n")))
	}

	return strings.Join(blocks, "\n\n")
}

// Render produces the complete fit card as markdown.
func (f Fit) Render() string {
	parts := []string{f.Heading()}
	if body := f.Body(); body != "" {
		parts = append(parts, body)
	}
	parts = append(parts, "When: "+f.When())
	return strings.Join(parts, "\n\n")
}
