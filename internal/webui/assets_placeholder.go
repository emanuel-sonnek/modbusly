//go:build !embedui

package webui

import "embed"

// Embedded reports whether the binary contains the built frontend.
const Embedded = false

const embeddedDir = "placeholder"

//go:embed placeholder
var embedded embed.FS
