// Package flags configures flag parsing for the spotplay CLI.
package flags

import (
	"io"

	"github.com/spf13/pflag"
)

// New returns a silent flag set that stops parsing at the first positional argument.
func New(name string) *pflag.FlagSet {
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SetInterspersed(false)
	return fs
}
