// Package tui is an interactive Spotify remote: what's playing with its cover
// art, the queue, and Connect devices.
package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"spotplay/internal/spotify"
	"spotplay/internal/tui/termimage"
)

// Options configures [Run].
type Options struct {
	Input  io.Reader
	Output *os.File
	// Transport is the --transport setting, as for other commands.
	Transport string
	// Theme is auto, gruvbox-dark or gruvbox-light; see [ParseTheme].
	Theme string
	// ImageProtocol is auto, kitty, iterm2 or none.
	ImageProtocol string
}

// ValidateOptions checks the settings before the terminal is taken over.
func ValidateOptions(opts Options) error {
	if _, err := ParseTheme(opts.Theme); err != nil {
		return err
	}
	if _, err := termimage.ParseSetting(opts.ImageProtocol); err != nil {
		return err
	}
	return nil
}

// Run shows the TUI until the user quits.
func Run(ctx context.Context, opts Options) error {
	theme, err := ParseTheme(opts.Theme)
	if err != nil {
		return err
	}
	imageSetting, err := termimage.ParseSetting(opts.ImageProtocol)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	profile := colorprofile.Detect(opts.Output, os.Environ())
	cover, imageOutput := enableImages(opts.Output, imageSetting, profile, os.Getenv)
	m := newModel(ctx, newSpotifyPlayer(opts.Transport), theme, cover, time.Now, spotify.ActiveCooldown)
	options := []tea.ProgramOption{tea.WithContext(ctx), tea.WithInput(opts.Input)}
	if imageOutput != nil {
		options = append(options, tea.WithOutput(imageOutput))
	} else {
		options = append(options, tea.WithOutput(opts.Output))
	}
	if cover.enabled() {
		// Placeholder cells identify images by 24-bit color, which every
		// supported terminal renders.
		options = append(options, tea.WithColorProfile(colorprofile.TrueColor))
	}
	_, err = tea.NewProgram(m, options...).Run()
	if imageOutput != nil {
		_ = imageOutput.Close()
	}
	if errors.Is(err, tea.ErrInterrupted) || (errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil) {
		return nil
	}
	return err
}

// enableImages sets up cover art when the terminal supports it. When the
// environment doesn't identify the terminal, as over SSH, auto asks the
// terminal itself once the program runs. Images need color, so NO_COLOR
// disables them.
func enableImages(
	file *os.File,
	setting string,
	profile colorprofile.Profile,
	getenv func(string) string,
) (*coverArt, *termimage.Output) {
	if file == nil || profile < colorprofile.ANSI {
		return nil, nil
	}
	protocol := termimage.Resolve(setting, getenv)
	if protocol == termimage.None && setting != termimage.SettingAuto {
		return nil, nil
	}
	output := termimage.NewOutput(file, protocol)
	cell, _ := termimage.QueryCellSize(file.Fd())
	return newCoverArt(protocol, output, cell), output
}
