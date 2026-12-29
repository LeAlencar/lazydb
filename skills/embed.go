// Package skills embeds the portable instructions shipped with the CLI.
package skills

import _ "embed"

//go:embed lazydb/SKILL.md
var LazyDB string
