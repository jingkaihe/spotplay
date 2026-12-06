package cli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"spotplay/internal/auth"
	"spotplay/internal/config"
	"spotplay/internal/tui"
)

func newTUICommand(streams Streams) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Control playback interactively, with cover art",
		Long: "Show what's playing with its cover art and the queue, search, browse albums, " +
			"artists and playlists, and control playback with the keyboard. Press ? for keys. " +
			"It needs the web session login ('spotplay auth login --mode cookies').\n\n" +
			"The gruvbox theme follows the terminal's background unless --theme picks one. " +
			"Cover art uses the Kitty graphics protocol (Kitty, Ghostty) or iTerm2's inline images; " +
			"other terminals and multiplexers such as tmux show no art.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, err := config.Load(cmd.Flags())
			if err != nil {
				return err
			}
			opts := tui.Options{
				Input:         streams.Terminal,
				Theme:         settings.Theme,
				ImageProtocol: settings.ImageProtocol,
			}
			if err := tui.ValidateOptions(opts); err != nil {
				return err
			}
			if !auth.SPDCConfigured() {
				return errors.New("the TUI needs the web session login; run 'spotplay auth login --mode cookies'")
			}
			// Bubble Tea would otherwise open the controlling TTY itself.
			out, ok := streams.Out.(*os.File)
			if streams.Terminal == nil || !ok || !term.IsTerminal(int(out.Fd())) {
				return errors.New("the TUI needs a terminal for input and output")
			}
			opts.Output = out
			return tui.Run(cmd.Context(), opts)
		},
	}
	config.RegisterTUI(cmd.Flags())
	return cmd
}
