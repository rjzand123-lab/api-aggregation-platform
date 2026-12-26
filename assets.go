// Package assets supplies public files to the first-run installer.
// The normal site keeps serving its own files, including renamed admin directories.
package assets

import (
	"embed"
	"os"
)

//go:embed index.html pricing.html 404.html static/install.html static/js/*.js static/css/*.css static/selfuse static/tools user/*.html yqapi/*.html
var site embed.FS

// Bootstrap is only used in a clean installation. CopyFS refuses to replace existing files.
func Bootstrap(root string) error { return os.CopyFS(root, site) }
