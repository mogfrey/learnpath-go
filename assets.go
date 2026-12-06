// Package learnpath holds the assets shipped with the challenge starter so
// the binary is self-contained. The application code lives under internal/.
package learnpath

import _ "embed"

// SkillsJSON is the official Proxify skill graph (skills.json), unmodified.
//
//go:embed skills.json
var SkillsJSON []byte
