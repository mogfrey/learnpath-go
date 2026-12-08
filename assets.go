// Package learnpath holds the assets shipped with the challenge starter so
// the binary is self-contained. The application code lives under internal/.
package learnpath

import (
	"embed"
	"io/fs"
)

// SkillsJSON is the official Proxify skill graph (skills.json), unmodified.
//
//go:embed skills.json
var SkillsJSON []byte

// catalogFiles embeds skills.json and any skills*.json beside it. The glob
// always matches skills.json, so the build works before the offline
// exercise catalog (skills.enriched.json) is delivered, and picks it up
// on the next build once it is in place.
//
//go:embed skills*.json
var catalogFiles embed.FS

// EnrichedJSON returns the embedded skills.enriched.json. ok is false when
// the file was not present at build time.
func EnrichedJSON() (data []byte, ok bool) {
	b, err := fs.ReadFile(catalogFiles, "skills.enriched.json")
	return b, err == nil
}

// ChecklistsJSON returns the embedded skills.checklists.json, the offline
// catalog with mini-task checklists added. It is a separate file, so
// skills.enriched.json stays as delivered. ok is false when the file was
// not present at build time.
func ChecklistsJSON() (data []byte, ok bool) {
	b, err := fs.ReadFile(catalogFiles, "skills.checklists.json")
	return b, err == nil
}
