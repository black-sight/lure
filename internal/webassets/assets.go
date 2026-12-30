package webassets

import "embed"

//go:embed app.css blacksight.svg dashboard.js
var Files embed.FS
