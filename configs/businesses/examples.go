// Package businesses embeds the example business configurations used by demo.
// These files are the single source for both the binary and the user-facing copies.
package businesses

import "embed"

// Examples contains only the two example configurations, not any other files
// that may be placed in this directory.
//
//go:embed example-dental.yaml example-workers-comp.yaml
var Examples embed.FS
