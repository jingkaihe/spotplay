package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"unicode"

	"golang.org/x/term"

	"spotplay/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	streams := cli.Streams{Out: os.Stdout, Err: os.Stderr}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		streams.Terminal = os.Stdin
	}
	if err := cli.Run(ctx, os.Args[1:], streams); err != nil {
		message := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, err.Error())
		fmt.Fprintln(os.Stderr, "spotplay:", message)
		os.Exit(1)
	}
}
