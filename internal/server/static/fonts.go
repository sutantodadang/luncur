// Package staticassets exposes the shared, self-hosted Luncur fonts.
package staticassets

import "embed"

// Fonts is the vendored IBM Plex font collection.
//
//go:embed *.woff2
var Fonts embed.FS
