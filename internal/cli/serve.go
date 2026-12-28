package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pflege-de-labs/okf-mcp/internal/bundle"
	"github.com/pflege-de-labs/okf-mcp/internal/health"
	"github.com/pflege-de-labs/okf-mcp/internal/landing"
	"github.com/pflege-de-labs/okf-mcp/internal/toolpack"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 10 * time.Second
)

// ServeCmd runs the MCP server.
type ServeCmd struct {
	Transport string   `help:"Transport to serve on." enum:"stdio,http" default:"stdio"`
	Addr      string   `help:"Address to listen on in http transport mode." default:":8000"`
	Packs     []string `help:"Tool-packs to enable. The okf pack additionally requires --bundle." default:"crossplane"`

	// sep:"none" keeps commas inside git URLs intact.
	Bundles []string `name:"bundle" help:"OKF bundle as name=source, repeatable. Source is a local directory or a git URL such as https://github.com/owner/repo.git//catalog?ref=<commit>." sep:"none"`

	GitHubToken string `help:"GitHub token used by the crossplane tool-pack, for higher API rate limits." env:"GITHUB_TOKEN"`
	CacheDir    string `help:"Directory for local Git caches (crossplane tool-pack snapshots, OKF bundles)." type:"path" default:"${cache_dir}" completion:"<directory>"`
}

// Validate rejects flag combinations that cannot work, before anything starts.
func (s *ServeCmd) Validate() error {
	if slices.Contains(s.Packs, "okf") && len(s.Bundles) == 0 {
		return errors.New("the okf tool-pack requires at least one --bundle")
	}
	return nil
}

// Run builds the server from the enabled tool-packs and serves it until ctx
// is cancelled.
func (s *ServeCmd) Run(ctx context.Context, logger *slog.Logger) error {
	server := mcp.NewServer(&mcp.Implementation{Name: appName, Version: Version}, nil)

	available, err := s.toolPacks(ctx, logger)
	if err != nil {
		return err
	}
	if err := toolpack.RegisterAll(ctx, server, available, s.Packs); err != nil {
		return fmt.Errorf("register tool-packs: %w", err)
	}

	switch s.Transport {
	case "stdio":
		logger.Info("serving over stdio")
		return server.Run(ctx, &mcp.StdioTransport{})
	case "http":
		return s.serveHTTP(ctx, server, logger)
	default:
		return fmt.Errorf("unknown transport %q", s.Transport)
	}
}

func (s *ServeCmd) serveHTTP(ctx context.Context, server *mcp.Server, logger *slog.Logger) error {
	ready := &health.Ready{}

	mux := http.NewServeMux()
	mux.Handle("/healthz", health.LivezHandler())
	mux.Handle("/readyz", ready.ReadyzHandler())
	// {$} matches only the root, so unknown paths still 404.
	mux.Handle("GET /{$}", landing.Handler(s.landingInfo(), logger))
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, nil))

	ready.SetReady()

	httpServer := &http.Server{
		Addr:    s.Addr,
		Handler: mux,
		// No read/write timeouts: streamable HTTP keeps responses open.
		ReadHeaderTimeout: readHeaderTimeout,
	}

	logger.Info("serving over streamable http", "addr", s.Addr)
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.ListenAndServe() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	// ctx is already cancelled; the grace period needs a fresh deadline.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		// Open streamable HTTP sessions outlive the grace period; drop them.
		logger.Warn("graceful shutdown incomplete, closing connections", "error", err)
		return httpServer.Close()
	}
	return nil
}

func (s *ServeCmd) landingInfo() landing.Info {
	info := landing.Info{Name: appName, Version: Version, Packs: s.Packs}
	// Bundles are loaded without the okf pack too, but only served with it.
	if !slices.Contains(s.Packs, "okf") {
		return info
	}
	for _, spec := range s.Bundles {
		parsed, err := bundle.ParseSpec(spec)
		if err != nil {
			continue
		}
		repo, subdir, ref := parsed.Location()
		info.Bundles = append(info.Bundles, landing.Bundle{Name: parsed.Name, Repo: repo, Subdir: subdir, Ref: ref})
	}
	return info
}
