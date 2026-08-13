// Package webui embeds the built React admin console. The console is
// produced by `npm run build` inside web/ and compiled into the gateway
// binary so deployment stays a single file.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the embedded build output (index.html + assets/).
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
