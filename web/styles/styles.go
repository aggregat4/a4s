// Package styles embeds the shared stylesheets, so that server-rendered Go
// applications can serve them without a bundler.
package styles

import "embed"

// FS holds tokens.css, base.css, wordmark.css and wordmark-grain.png.
//
//go:embed *.css *.png
var FS embed.FS
