package cli

import (
	"fmt"

	"github.com/alecthomas/kong"
)

// VersionCmd reports the program version.
type VersionCmd struct{}

// Run writes the version to stdout.
func (VersionCmd) Run(kctx *kong.Context) error {
	_, err := fmt.Fprintln(kctx.Stdout, Version)
	return err
}
