package cli

import (
	"fmt"

	"github.com/alecthomas/kong"
	mangokong "github.com/alecthomas/mango-kong"
	"github.com/muesli/roff"
)

// ManCmd generates the man page from the command tree.
type ManCmd struct{}

// Run writes the man page in roff format to stdout.
func (ManCmd) Run(kctx *kong.Context) error {
	page := mangokong.NewManPage(1, kctx.Model)
	_, err := fmt.Fprint(kctx.Stdout, page.Build(roff.NewDocument()))
	return err
}
