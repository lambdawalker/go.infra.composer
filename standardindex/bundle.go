// Package standardindex distributes the exact Go program and Lambda sources
// pinned by the wizard, including their module checksums.
package standardindex

import "embed"

//go:embed go.mod go.sum catalog.json cmd customdomain program stack indexapi indexruntime
var Files embed.FS
