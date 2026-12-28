package cli

import (
	"github.com/alecthomas/kong"
	"github.com/miekg/king"
)

// CompletionCmd generates shell completion scripts from the command tree.
type CompletionCmd struct {
	Shell string `arg:"" enum:"bash,zsh,fish" help:"Shell to generate completions for."`
}

// Run writes the completion script to stdout.
func (c *CompletionCmd) Run(kctx *kong.Context) error {
	var gen king.Completer
	switch c.Shell {
	case "bash":
		gen = &king.Bash{}
	case "zsh":
		gen = &king.Zsh{}
	default:
		gen = &king.Fish{}
	}

	gen.Completion(kctx.Model.Node, "")
	_, err := kctx.Stdout.Write(gen.Out())
	return err
}
