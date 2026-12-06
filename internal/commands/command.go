package commands

import (
	"errors"
	"fmt"
	"io"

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
		newAlbumCommand(run),
		newShowCommand(run),
		newLibraryCommand(run),
		newPlaylistCommand(run),
	)
}

// Build parses a player or catalog command line, such as
// Build("queue", "add", uri), into the request the CLI would send, with the
// same validation. Put "--" before untrusted positional text.
func Build(args ...string) (Request, error) {
	root := &cobra.Command{Use: "spotplay", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{}, args...))
	var r Request
	built := false
	AddCommands(root, func(_ *cobra.Command, request Request) error {
		r, built = request, true
		return nil
	})
	if err := root.Execute(); err != nil {
		return Request{}, err
	}
	if !built {
		return Request{}, errors.New("expected a player or catalog action")
	}
	return r, nil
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
