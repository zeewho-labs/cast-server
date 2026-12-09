package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

// EmbeddedStaticFS returns the embedded frontend build directory (stripped of
// the "dist" prefix). On a fresh checkout it contains only .gitkeep so Go builds
// succeed without running npm first.
func EmbeddedStaticFS() fs.FS {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return embeddedDist
	}
	return sub
}
