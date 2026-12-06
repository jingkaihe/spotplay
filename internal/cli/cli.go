// Package cli wires Cobra commands to settings, authentication, and the Spotify client.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"spotplay/internal/commands"
	"spotplay/internal/config"
	"spotplay/internal/spotify"
	"spotplay/internal/version"
)

// Streams keeps prompts and progress separate from command output. Terminal is
// nil for unattended invocations: they must never block on an input prompt.
type Streams struct {
	Terminal io.Reader
	Out      io.Writer
	Err      io.Writer
}

func Run(ctx context.Context, args []string, streams Streams) error {
	root := newRootCommand(streams)
	if args == nil {
		args = []string{} // Cobra would otherwise read the process arguments.
	}
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func newRootCommand(streams Streams) *cobra.Command {
	build := version.Get().String()
	root := &cobra.Command{
		Use:           "spotplay",
		Short:         "Control Spotify from the terminal",
		Long:          "Control Spotify from the terminal. Start with 'spotplay auth' to sign in.",
		Version:       build,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.SetOut(streams.Out)
	root.SetErr(streams.Err)
	root.SetVersionTemplate("{{.Version}}\n")
	config.Register(root.PersistentFlags())
	root.AddCommand(newAuthCommand(streams), newTUICommand(streams), &cobra.Command{
		Use:   "version",
		Short: "Print the version and build information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), build)
			return err
		},
	})
	commands.AddCommands(root, runSpotifyRequest)
	return root
}

// Load settings only for actions that use them, not for help, completion, or
// version. Cobra has already parsed the inherited flags before invoking RunE.
func loadSettings(cmd *cobra.Command) (config.Settings, error) {
	return config.Load(cmd.Root().PersistentFlags())
}

func runSpotifyRequest(cmd *cobra.Command, r commands.Request) error {
	settings, err := loadSettings(cmd)
	if err != nil {
		return err
	}
	data, err := spotify.Execute(cmd.Context(), r, settings.Transport, settings.Wait, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	return spotify.Render(cmd.OutOrStdout(), r, data, settings.JSON)
}
