// Package cli parses commands and connects them to the Spotify client.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/pflag"

	"spotplay/internal/commands"
	"spotplay/internal/config"
	"spotplay/internal/flags"
	"spotplay/internal/spotify"
	"spotplay/internal/version"
)

const usage = `spotplay — control Spotify from the terminal

Usage: spotplay [global flags] COMMAND [options] [arguments]

Start with 'spotplay auth' to sign in or 'spotplay help auth' for setup.`

const versionHelp = `Version:
  version      Print the version, commit, build time, Go version and platform
               (same as --version)`

type commandGroup struct {
	help  string
	build func([]string) (commands.Request, error)
}

func group(name string) (commandGroup, error) {
	switch name {
	case "auth":
		return commandGroup{help: authHelp}, nil
	case "version":
		return commandGroup{help: versionHelp}, nil
	case "library", "search", "playlist":
		return commandGroup{help: commands.CatalogHelp, build: commands.Catalog}, nil
	case "queue", "status", "devices", "transfer", "play", "pause", "next", "previous",
		"volume", "seek", "repeat", "shuffle":
		return commandGroup{help: commands.PlayerHelp, build: commands.Player}, nil
	default:
		return commandGroup{}, fmt.Errorf("unknown command %q; run 'spotplay help'", name)
	}
}

func help(out io.Writer, globals *pflag.FlagSet, args []string) error {
	if len(args) == 0 {
		_, err := fmt.Fprintf(out, "%s\n\nGlobal flags:\n%s\n%s\n\n%s\n\n%s\n\n%s\n",
			usage, globals.FlagUsages(), commands.PlayerHelp, commands.CatalogHelp, authHelp, versionHelp)
		return err
	}
	g, err := group(args[0])
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, g.help)
	return err
}

// Streams keeps prompts and progress separate from command output. Terminal is
// nil for unattended invocations: they must never block on an input prompt.
type Streams struct {
	Terminal io.Reader
	Out      io.Writer
	Err      io.Writer
}

func Run(ctx context.Context, args []string, streams Streams) error {
	out := streams.Out
	globals := flags.New("spotplay")
	config.Register(globals)
	showVersion := globals.Bool("version", false, "print version information and exit")
	if err := globals.Parse(args); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return help(out, globals, nil)
		}
		return err
	}
	// Version output must not depend on settings, so it runs before config.Load.
	if *showVersion {
		return printVersion(out, nil)
	}
	args = globals.Args()
	if len(args) == 0 {
		return help(out, globals, nil)
	}
	if args[0] == "help" {
		return help(out, globals, args[1:])
	}
	g, err := group(args[0])
	if err != nil {
		return err
	}
	if len(args) > 1 && (args[1] == "--help" || args[1] == "-h" || (args[0] == "auth" && args[1] == "help")) {
		return help(out, globals, args[:1])
	}
	if args[0] == "version" {
		return printVersion(out, args[1:])
	}
	settings, err := config.Load(globals)
	if err != nil {
		return err
	}
	if args[0] == "auth" {
		return authRun(ctx, args[1:], streams, settings)
	}
	r, err := g.build(args)
	if errors.Is(err, pflag.ErrHelp) {
		return help(out, globals, args[:1])
	}
	if err != nil {
		return err
	}
	data, err := spotify.Execute(ctx, r, settings.Transport, settings.Wait, streams.Err)
	if err != nil {
		return err
	}
	return spotify.Render(out, r, data, settings.JSON)
}

func printVersion(out io.Writer, args []string) error {
	if len(args) > 0 {
		return errors.New("version takes no arguments")
	}
	_, err := fmt.Fprintln(out, version.Get())
	return err
}
