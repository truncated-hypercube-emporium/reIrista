// Package reirista embeds the web assets and license into the binary, so the
// server is a single file plus its data directory.
package reirista

import "embed"

//go:embed web/templates web/static LICENSE
var Assets embed.FS
