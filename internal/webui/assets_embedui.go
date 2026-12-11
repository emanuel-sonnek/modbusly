//go:build embedui

package webui

import "embed"

// Embedded reports whether the binary contains the built frontend.
const Embedded = true

const embeddedDir = "dist"

// The all: prefix also embeds files whose names start with "." or "_",
// which Vite may emit.
//
//go:embed all:dist
var embedded embed.FS
