// Package skills embeds this server's skills: one directory per skill, holding
// SKILL.md and any supporting files. internal/server serves them over MCP
// through internal/skillsfs.
//
// Put workflow rules and multi-step procedures here, and keep tool
// descriptions short (see docs/process.md). Replace the example skill with
// this server's own, or delete it: an empty folder serves no skills.
package skills

import "embed"

// FS holds every skill directory. Files starting with "." or "_" are left
// out, as go:embed leaves them out.
//
//go:embed *
var FS embed.FS
