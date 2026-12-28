// Package cli defines the okf-mcp command line: the kong command tree, its
// configuration sources, and the commands themselves.
package cli

import (
	"path/filepath"

	"github.com/alecthomas/kong"
	kongyaml "github.com/alecthomas/kong-yaml"
)

const appName = "okf-mcp"

// Version is set at build time: -ldflags "-X github.com/pflege-de-labs/okf-mcp/internal/cli.Version=...".
var Version = "dev"

// CLI is the root of the okf-mcp command tree. Commands receive the context
// and logger bound by main through their Run method.
type CLI struct {
	Config kong.ConfigFlag `help:"YAML config file, overriding $XDG_CONFIG_HOME/okf-mcp/config.yaml. Server flags are nested under their command, e.g. serve.transport." type:"path" placeholder:"FILE" completion:"<file>"`

	// withargs keeps invocations without a subcommand (okf-mcp --transport=http)
	// working, e.g. for local MCP client configs.
	Serve      ServeCmd      `cmd:"" default:"withargs" help:"Serve MCP tools over stdio or streamable HTTP."`
	Man        ManCmd        `cmd:"" help:"Write the man page to stdout."`
	Completion CompletionCmd `cmd:"" help:"Write a shell completion script to stdout."`
	Version    VersionCmd    `cmd:"" help:"Print the version and exit."`
}

// Options returns the kong options that describe the application: name,
// default values, and the YAML config file, located per the XDG Base
// Directory Specification.
func Options() []kong.Option {
	configPath := filepath.Join(configHome(), appName, "config.yaml")

	return []kong.Option{
		kong.Name(appName),
		kong.Description("MCP server for delivering Open Knowledge Format (OKF) catalogs and related tool-packs."),
		kong.Vars{"cache_dir": filepath.Join(cacheHome(), appName)},
		kong.Configuration(kongyaml.Loader, configPath),
	}
}
