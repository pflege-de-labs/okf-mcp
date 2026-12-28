package cli

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/pflege-de-labs/okf-mcp/internal/bundle"
	"github.com/pflege-de-labs/okf-mcp/internal/catalog"
	"github.com/pflege-de-labs/okf-mcp/internal/crossplanepack"
	"github.com/pflege-de-labs/okf-mcp/internal/okfpack"
	"github.com/pflege-de-labs/okf-mcp/internal/toolpack"
)

const bundleFetchTimeout = 2 * time.Minute

// toolPacks returns every tool-pack the configuration can provide; Packs
// selects which of them are registered.
func (s *ServeCmd) toolPacks(ctx context.Context, logger *slog.Logger) ([]toolpack.ToolPack, error) {
	var available []toolpack.ToolPack

	if len(s.Bundles) > 0 {
		cat, err := s.loadCatalog(ctx, logger)
		if err != nil {
			return nil, err
		}
		available = append(available, okfpack.New(cat))
	}

	available = append(available, crossplanepack.New(crossplanepack.Options{
		GitHubToken: s.GitHubToken,
		CacheDir:    s.CacheDir,
	}))
	return available, nil
}

func (s *ServeCmd) loadCatalog(ctx context.Context, logger *slog.Logger) (*catalog.Catalog, error) {
	fetcher := &bundle.Fetcher{CacheDir: s.CacheDir, Timeout: bundleFetchTimeout}

	var bundles []catalog.Bundle
	for _, spec := range s.Bundles {
		parsed, err := bundle.ParseSpec(spec)
		if err != nil {
			return nil, err
		}
		dir, err := fetcher.Resolve(ctx, parsed)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, catalog.Bundle{Name: parsed.Name, Dir: dir})
	}

	cat, err := catalog.Load(bundles...)
	if err != nil {
		return nil, fmt.Errorf("load OKF bundles: %w", err)
	}
	for _, w := range cat.Warnings {
		logger.Warn("OKF document", "warning", w)
	}
	logger.Info("loaded OKF catalog", "bundles", len(bundles), "documents", cat.Len())
	return cat, nil
}
