// Package web carries the templates, styles and scripts inside the program.
package web

import "embed"

//go:generate go tool esbuild ts/app.ts ts/camera.ts --bundle --minify --format=esm --target=es2022 --outdir=static/js --log-level=warning

//go:embed all:templates
var Templates embed.FS

//go:embed all:static
var Static embed.FS
