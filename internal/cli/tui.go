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
		Long: "Show what's playing with its cover art, the queue, and your Connect devices, " +
			"and control playback with the keyboard. Press ? for keys.\n\n" +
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
				Transport:     settings.Transport,
				Theme:         settings.Theme,
				ImageProtocol: settings.ImageProtocol,
			}
			if err := tui.ValidateOptions(opts); err != nil {
				return err
			}
			// Bubble Tea would otherwise open the controlling TTY itself.
			out, ok := streams.Out.(*os.File)
			if streams.Terminal == nil || !ok || !term.IsTerminal(int(out.Fd())) {
				return errors.New("the TUI needs a terminal for input and output")
			}
			if !auth.Inspect().Configured {
				return errors.New("not signed in; run 'spotplay auth' first")
			}
			opts.Output = out
			return tui.Run(cmd.Context(), opts)
		},
	}
	config.RegisterTUI(cmd.Flags())
	return cmd
}
