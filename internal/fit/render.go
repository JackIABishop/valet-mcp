// Package fit renders a logged outfit as a fit drop.
//
// The renderer produces a readable outfit summary. MCP responses also carry
// structured wardrobe data so clients can choose their own presentation.
package fit

import (
	"fmt"
	"strings"
	"time"
)

// section groups roles under one of the three headers in the fit drop.
type section struct {
	header string
	roles  []role
}

type role struct {
	name  string
	emoji string
	label string
}

// layout is the running order of a fit drop. A role with nothing against it is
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
		{"whoop", "⌚", "Whoop"},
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
// validation. Order matches the fit drop.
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

// Line is one entry in a fit drop.
type Line struct {
	Role   string
	Value  string // the item, or free text for spf and extras
	Detail string // the variation worn: "black/tan NATO", "70% rain, gusty"
}

// Fit is everything needed to render a fit drop.
type Fit struct {
	Date         time.Time
	WeatherEmoji string
	Title        string
	Description  string
	Lines        []Line
}

// Heading renders the heading: "🌧️ September 4 — Office + Haircut".
// It is exposed separately for clients that render their own summary.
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

// Body renders the outfit description and clothing/accessory sections.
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
				lines = append(lines, fmt.Sprintf("%s %s: %s", r.emoji, r.label, value))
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

// Render produces a complete readable outfit summary.
func (f Fit) Render() string {
	parts := []string{f.Heading()}
	if body := f.Body(); body != "" {
		parts = append(parts, body)
	}
	return strings.Join(parts, "\n\n")
}
