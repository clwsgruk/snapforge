// Package httpserver serves the dashboard API and embedded frontend.
package httpserver

import "embed"

// FrontendAssets contains the production SPA built with `vp build`.
//
//go:embed all:dist
var FrontendAssets embed.FS
