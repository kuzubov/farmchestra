package intake

import "embed"

// Pack is the knowledge pack for sending programs (served as a zip):
// SKILL.md for an AI assistant, REFERENCE.md and a Python client.
//
//go:embed pack
var Pack embed.FS
