// Package toolpack defines the plugin interface tool-packs register against,
// so the core server stays agnostic of any particular OKF set.
package toolpack

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolPack registers a related group of MCP tools against a server.
type ToolPack interface {
	Name() string
	Register(ctx context.Context, server *mcp.Server) error
}

// RegisterAll registers every named pack in packs, in order, against server.
// It returns an error naming the first pack whose name isn't found.
func RegisterAll(ctx context.Context, server *mcp.Server, available []ToolPack, names []string) error {
	byName := make(map[string]ToolPack, len(available))
	for _, p := range available {
		byName[p.Name()] = p
	}

	for _, name := range names {
		p, ok := byName[name]
		if !ok {
			return &UnknownPackError{Name: name}
		}
		if err := p.Register(ctx, server); err != nil {
			return err
		}
	}
	return nil
}

// UnknownPackError is returned when a requested tool-pack name has no
// matching ToolPack.
type UnknownPackError struct {
	Name string
}

func (e *UnknownPackError) Error() string {
	return "unknown tool-pack: " + e.Name
}
