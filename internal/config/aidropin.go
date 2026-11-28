// SPDX-License-Identifier: GPL-3.0-or-later

package config

import _ "embed" // The drop-in is a file of its own.

// AIDropIn is the drop-in that turns AI assistance on with Claude Code, in
// the file system given to Load; `emergup config ai` writes it.
const AIDropIn = DropInDir + "/50-ai.toml"

// AIBackendKey is the key that AIDropIn sets, as Origins names it.
const AIBackendKey = "ai.backend"

// AIDropInText is what AIDropIn holds.
//
//go:embed ai-claude-code.toml
var AIDropInText string
