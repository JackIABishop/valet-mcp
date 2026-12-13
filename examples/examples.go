// Package examples holds the demo wardrobe that `valet demo` loads.
//
// It lives as a plain JSON file so it doubles as a worked example of the
// import format: copy it, replace Alex's clothes with yours, and run
// `valet import`.
package examples

import _ "embed"

// DemoWardrobe is the demo wardrobe document.
//
//go:embed demo-wardrobe.json
var DemoWardrobe []byte
