package testutil

import "spotplay/internal/commands"

// BuildRequest parses a player or catalog command without executing it.
func BuildRequest(args []string) (commands.Request, error) {
	return commands.Build(args...)
}
