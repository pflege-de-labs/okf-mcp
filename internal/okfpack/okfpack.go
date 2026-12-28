// Package okfpack is the generic OKF tool-pack: search, get, and relations
// tools that work against Open Knowledge Format (OKF) bundles.
package okfpack

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pflege-de-labs/okf-mcp/internal/catalog"
)

// Pack registers the generic OKF catalog tools against a single loaded
// catalog.
type Pack struct {
	catalog *catalog.Catalog
}

// New returns a tool-pack serving cat.
func New(cat *catalog.Catalog) *Pack {
	return &Pack{catalog: cat}
}

func (p *Pack) Name() string { return "okf" }

func (p *Pack) Register(_ context.Context, server *mcp.Server) error {
	mcp.AddTool(server, &mcp.Tool{
		Name: "okf_search",
		Description: "Search the OKF knowledge catalog for concepts matching a query. Matches titles, " +
			"descriptions, tags, and bodies; returns at most `limit` (default 10) ids for okf_get.",
	}, p.search)

	mcp.AddTool(server, &mcp.Tool{
		Name: "okf_get",
		Description: "Get one OKF concept by id (as returned by okf_search), including its type, " +
			"description, tags, sources, and Markdown body.",
	}, p.get)

	mcp.AddTool(server, &mcp.Tool{
		Name: "okf_relations",
		Description: "List the OKF concepts that a concept links to and the concepts that link to it. " +
			"The kind of relationship is described in the linking concept's body.",
	}, p.relations)

	return nil
}

type searchArgs struct {
	Query string `json:"query" jsonschema:"the search query"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum results to return (default 10, max 100)"`
}

type searchResult struct {
	ID          string `json:"id"`
	Type        string `json:"type,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Snippet     string `json:"snippet"`
}

type searchOutput struct {
	Results []searchResult `json:"results"`
	Total   int            `json:"total" jsonschema:"number of matches before the limit was applied"`
}

const (
	defaultSearchLimit = 10
	maxSearchLimit     = 100
)

// searchLimit keeps responses small; unset or invalid values fall back to the default.
func searchLimit(n int) int {
	switch {
	case n <= 0:
		return defaultSearchLimit
	case n > maxSearchLimit:
		return maxSearchLimit
	}
	return n
}

func (p *Pack) search(_ context.Context, _ *mcp.CallToolRequest, args searchArgs) (*mcp.CallToolResult, searchOutput, error) {
	matches := p.catalog.Search(args.Query)
	out := searchOutput{Total: len(matches)}
	if limit := searchLimit(args.Limit); len(matches) > limit {
		matches = matches[:limit]
	}
	out.Results = make([]searchResult, 0, len(matches))
	for _, m := range matches {
		out.Results = append(out.Results, searchResult{
			ID:          m.ID,
			Type:        m.Type,
			Title:       m.Title,
			Description: m.Description,
			Snippet:     m.Snippet,
		})
	}
	return nil, out, nil
}

type getArgs struct {
	ID string `json:"id" jsonschema:"the concept id, e.g. crossplane/core/composition"`
}

type getOutput struct {
	ID          string           `json:"id"`
	Type        string           `json:"type,omitempty"`
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Resource    string           `json:"resource,omitempty"`
	Tags        []string         `json:"tags,omitempty"`
	Sources     []catalog.Source `json:"sources,omitempty"`
	Body        string           `json:"body"`
}

func (p *Pack) get(_ context.Context, _ *mcp.CallToolRequest, args getArgs) (*mcp.CallToolResult, getOutput, error) {
	doc, ok := p.catalog.Get(args.ID)
	if !ok {
		return nil, getOutput{}, fmt.Errorf("concept %q not found", args.ID)
	}
	return nil, getOutput{
		ID:          doc.ID,
		Type:        doc.Type,
		Title:       doc.Title,
		Description: doc.Description,
		Resource:    doc.Resource,
		Tags:        doc.Tags,
		Sources:     doc.Sources,
		Body:        doc.Body,
	}, nil
}

type relationsArgs struct {
	ID string `json:"id" jsonschema:"the concept id"`
}

type relationEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type relationsOutput struct {
	LinksTo  []relationEntry `json:"links_to"`
	LinkedBy []relationEntry `json:"linked_by"`
}

func (p *Pack) relations(_ context.Context, _ *mcp.CallToolRequest, args relationsArgs) (*mcp.CallToolResult, relationsOutput, error) {
	outgoing, incoming, ok := p.catalog.Links(args.ID)
	if !ok {
		return nil, relationsOutput{}, fmt.Errorf("concept %q not found", args.ID)
	}
	return nil, relationsOutput{LinksTo: p.entries(outgoing), LinkedBy: p.entries(incoming)}, nil
}

func (p *Pack) entries(ids []string) []relationEntry {
	out := make([]relationEntry, 0, len(ids))
	for _, id := range ids {
		doc, _ := p.catalog.Get(id)
		out = append(out, relationEntry{ID: id, Title: doc.Title})
	}
	return out
}
