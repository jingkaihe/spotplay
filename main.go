package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"unicode"

	"spotplay/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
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
