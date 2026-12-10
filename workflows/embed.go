// Package workflows embeds the bundled workflow definitions.
package workflows

import "embed"

//go:embed *.yaml
var Bundled embed.FS
