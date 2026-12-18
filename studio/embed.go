// Package studio embeds the static Toolbelt Studio web frontend assets.
package studio

import "embed"

// Assets holds the embedded HTML, CSS, JS, and SVG files for Toolbelt Studio.
//
//go:embed index.html assets styles js
var Assets embed.FS
