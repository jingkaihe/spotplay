package testutil

import (
	"errors"
	"io"

	"github.com/spf13/cobra"

	"spotplay/internal/commands"
)

// BuildRequest parses a player or catalog command without executing it.
func BuildRequest(args []string) (commands.Request, error) {
	root := &cobra.Command{Use: "spotplay", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{}, args...))
	var r commands.Request
	commands.AddCommands(root, func(_ *cobra.Command, built commands.Request) error {
		r = built
		return nil
	})
	if err := root.Execute(); err != nil {
		return commands.Request{}, err
	}
	if r.Method == "" {
		return commands.Request{}, errors.New("expected a player or catalog action")
	}
	return r, nil
}
