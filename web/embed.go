// Package web embeds the built web interface.
package web

import "embed"

// Dist is filled by `npm run build`.
//
//go:embed all:dist
var Dist embed.FS
