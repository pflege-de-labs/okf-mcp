// Package crossplanepack ports okf-crossplane-v2's provider-CRD tool suite
// (github.com/jkroepke/okf-crossplane-v2, mcp/*.py) to Go as a tool-pack: it
// searches and fetches Crossplane provider CRDs, examples, and Terraform
// docs directly from GitHub, with no OKF catalog involved.
package crossplanepack

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultTimeout    = 15 * time.Second
	defaultGitTimeout = 30 * time.Second
)

// Pack registers the five Crossplane provider-CRD tools.
type Pack struct {
	github *GitHubSourceClient
	tools  *ProviderCRDTools
}

// Options configures the crossplane tool-pack.
type Options struct {
	// GitHubToken raises GitHub API/raw rate limits when set.
	GitHubToken string
	// CacheDir roots the local Git snapshot cache used to serve CRDs,
	// examples, and Terraform docs without repeated GitHub API calls.
	CacheDir string
}

// New builds the crossplane tool-pack per opts.
func New(opts Options) *Pack {
	var sourceCache *GitSourceCache
	if opts.CacheDir != "" {
		sourceCache = NewGitSourceCache(opts.CacheDir, defaultGitTimeout, "https://github.com")
	}

	sharedCache := newTTLCache(300*time.Second, 512)
	github := NewGitHubSourceClient(GitHubSourceOptions{
		Timeout:     defaultTimeout,
		Cache:       sharedCache,
		Token:       opts.GitHubToken,
		SourceCache: sourceCache,
	})
	tools := NewProviderCRDTools(github, ProviderCRDToolsOptions{
		Timeout:     defaultTimeout,
		Cache:       sharedCache,
		Token:       opts.GitHubToken,
		SourceCache: sourceCache,
	})

	return &Pack{github: github, tools: tools}
}

func (p *Pack) Name() string { return "crossplane" }

func (p *Pack) Register(_ context.Context, server *mcp.Server) error {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_versions",
		Description: "Resolve an OSS source and list its available versions. The name can be a short " +
			"package name such as provider-aws or function-go-templating, an account/package reference, " +
			"or a full xpkg.upbound.io/account/package:version reference. The returned provider is the " +
			"canonical OSS GitHub repository.",
	}, p.getVersions)

	mcp.AddTool(server, &mcp.Tool{
		Name: "provider_crd_search",
		Description: "Search CRDs in one explicit provider package version. The search term is a " +
			"case-insensitive shell wildcard matched against the group, kind, group/kind, and Kind.group " +
			"identities.",
	}, p.providerCRDSearch)

	mcp.AddTool(server, &mcp.Tool{
		Name: "provider_crd_get_definition",
		Description: "Get one provider CRD definition as YAML from an explicit package version. crd_name " +
			"accepts Kind, group/Kind, group/version/Kind, or a YAML fragment containing apiVersion and " +
			"kind. Optionally select a subtree with a dotted path such as .spec or .spec.versions[0].",
	}, p.providerCRDGetDefinition)

	mcp.AddTool(server, &mcp.Tool{
		Name: "provider_crd_get_examples",
		Description: "Get all matching YAML examples from an immutable provider source snapshot, under " +
			"examples/ and examples-generated/. When no API version is included in crd_name, the latest " +
			"served CRD API version is selected.",
	}, p.providerCRDGetExamples)

	mcp.AddTool(server, &mcp.Tool{
		Name: "provider_crd_get_terraform_docs",
		Description: "Get Terraform documentation content and source metadata for an Upjet CRD. The " +
			"provider Makefile selects the Terraform repository and version; the generated controller " +
			"identifies the exact Terraform resource name.",
	}, p.providerCRDGetTerraformDocs)

	return nil
}

type getVersionsArgs struct {
	Name string `json:"name" jsonschema:"the package name, account/package reference, or xpkg reference"`
}

func (p *Pack) getVersions(ctx context.Context, _ *mcp.CallToolRequest, args getVersionsArgs) (*mcp.CallToolResult, VersionsResult, error) {
	out, err := p.github.GetVersions(ctx, args.Name)
	return nil, out, err
}

type providerCRDArgs struct {
	ProviderName    string `json:"provider_name" jsonschema:"the provider or function name/repository"`
	ProviderVersion string `json:"provider_version" jsonschema:"an explicit version, or 'latest'"`
}

type providerCRDSearchArgs struct {
	providerCRDArgs
	CRDSearchTerm string `json:"crd_search_term" jsonschema:"a case-insensitive shell wildcard, e.g. '*Bucket*'"`
}

func (p *Pack) providerCRDSearch(ctx context.Context, _ *mcp.CallToolRequest, args providerCRDSearchArgs) (*mcp.CallToolResult, SearchOutput, error) {
	out, err := p.tools.Search(ctx, args.ProviderName, args.ProviderVersion, args.CRDSearchTerm)
	return nil, out, err
}

type providerCRDGetDefinitionArgs struct {
	providerCRDArgs
	CRDName string `json:"crd_name" jsonschema:"Kind, group/Kind, group/version/Kind, or a YAML fragment with apiVersion and kind"`
	Path    string `json:"path,omitempty" jsonschema:"an optional dotted subtree path, e.g. '.spec'"`
}

func (p *Pack) providerCRDGetDefinition(ctx context.Context, _ *mcp.CallToolRequest, args providerCRDGetDefinitionArgs) (*mcp.CallToolResult, DefinitionOutput, error) {
	out, err := p.tools.GetDefinition(ctx, args.ProviderName, args.ProviderVersion, args.CRDName, args.Path)
	return nil, out, err
}

type providerCRDGetExamplesArgs struct {
	providerCRDArgs
	CRDName string `json:"crd_name" jsonschema:"Kind, group/Kind, or group/version/Kind"`
}

func (p *Pack) providerCRDGetExamples(ctx context.Context, _ *mcp.CallToolRequest, args providerCRDGetExamplesArgs) (*mcp.CallToolResult, ExamplesOutput, error) {
	out, err := p.tools.GetExamples(ctx, args.ProviderName, args.ProviderVersion, args.CRDName)
	return nil, out, err
}

type providerCRDGetTerraformDocsArgs struct {
	providerCRDArgs
	CRDName string `json:"crd_name" jsonschema:"Kind, group/Kind, or group/version/Kind"`
}

func (p *Pack) providerCRDGetTerraformDocs(ctx context.Context, _ *mcp.CallToolRequest, args providerCRDGetTerraformDocsArgs) (*mcp.CallToolResult, TerraformDocsOutput, error) {
	out, err := p.tools.GetTerraformDocs(ctx, args.ProviderName, args.ProviderVersion, args.CRDName)
	return nil, out, err
}
