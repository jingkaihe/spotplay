package commands

import (
	"fmt"

	"github.com/spf13/cobra"
)

// AddCommands registers commands that produce Spotify requests. The caller
// decides how to execute and render those requests.
func AddCommands(root *cobra.Command, run func(*cobra.Command, Request) error) {
	addPlayerCommands(root, run)
	root.AddCommand(
		newSearchCommand(run),
		newTrackCommand(run),
		newArtistCommand(run),
		newLibraryCommand(run),
		newPlaylistCommand(run),
	)
}

type requestRunner func(*cobra.Command, Request) error
type requestBuilder func([]string) (Request, error)

func commandGroup(name, short string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
}

func requestCommand(use, short string, args cobra.PositionalArgs, run requestRunner, build requestBuilder) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  args,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := build(args)
			if err != nil {
				return fmt.Errorf("%s: %w", cmd.CommandPath(), err)
			}
			return run(cmd, r)
		},
	}
}
