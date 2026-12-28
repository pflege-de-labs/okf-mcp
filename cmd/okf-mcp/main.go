// Command okf-mcp serves Open Knowledge Format (OKF) catalogs and related
// tool-packs over the Model Context Protocol.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"

	"github.com/pflege-de-labs/okf-mcp/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// stdout carries the MCP stdio transport, so logs go to stderr.
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	var app cli.CLI
	opts := append(cli.Options(),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Bind(logger),
	)
	kctx := kong.Parse(&app, opts...)

	if err := kctx.Run(); err != nil {
		stop()
		kctx.FatalIfErrorf(err)
	}
}
