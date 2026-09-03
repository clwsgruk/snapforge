// Package httpserver serves the dashboard API and embedded frontend.
package httpserver

import "embed"

// frontendAssets contains the production SPA built with `vp build`.
//
//go:embed all:dist
var frontendAssets embed.FS
