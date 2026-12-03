package mcp

var queryTools = map[string]bool{
	"get_style_brief": true, "get_wardrobe": true, "get_rotation_state": true,
	"get_outfit_history": true, "get_changeover_plan": true,
}

// ReadOnlyTools removes mutation tools from both discovery and dispatch.
func ReadOnlyTools(tools []Tool) []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if queryTools[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

func toolAnnotations(name string) map[string]any {
	read := queryTools[name]
	return map[string]any{"readOnlyHint": read, "destructiveHint": !read, "openWorldHint": false}
}
