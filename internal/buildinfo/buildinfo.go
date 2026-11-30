// Package buildinfo holds the product identity and build metadata.
//
// Name is the single source of truth for the product name. Use
// scripts/rename.sh to change it across the repository.
package buildinfo

import "strings"

// Name is the product name. Change it with scripts/rename.sh.
const Name = "agent-otel"

// Build metadata, injected at build time via -ldflags "-X".
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// EnvPrefix returns the environment variable prefix for this product.
func EnvPrefix() string {
	return EnvPrefixFor(Name)
}

// EnvPrefixFor derives an environment variable prefix from a product name,
// e.g. "agent-otel" becomes "AGENT_OTEL_".
func EnvPrefixFor(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_"
}
