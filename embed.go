package webembed

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var distFS embed.FS

// DistFS returns the embedded Vue 3 build output rooted at web/dist.
func DistFS() (fs.FS, error) {
	return fs.Sub(distFS, "web/dist")
}
