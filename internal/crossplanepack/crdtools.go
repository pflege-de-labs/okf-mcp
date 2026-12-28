package crossplanepack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ProviderToolError is raised when provider source data cannot satisfy a
// tool request.
type ProviderToolError struct{ msg string }

func (e *ProviderToolError) Error() string { return e.msg }

func providerToolErrorf(format string, args ...any) error {
	return &ProviderToolError{msg: fmt.Sprintf(format, args...)}
}

// SourceFileNotFound is raised when an expected source file does not exist.
type SourceFileNotFound struct{ Path string }

func (e *SourceFileNotFound) Error() string { return fmt.Sprintf("source file not found: %s", e.Path) }

// sourceCatalog is the subset of GitHubSourceClient that ProviderCRDTools
// depends on, kept as an interface for testability.
type sourceCatalog interface {
	SearchResources(ctx context.Context, provider, pattern, version string, limit int) (SearchResourcesResult, error)
	GetDefinitions(ctx context.Context, provider, resourceName, version, path string) (DefinitionsResult, error)
}

// ProviderSource pins a provider repository at an immutable ref.
type ProviderSource struct {
	Repository string
	Ref        string
}

var kubernetesAPIVersion = regexp.MustCompile(`^v(?P<major>[1-9]\d*)(?:(?P<stage>alpha|beta)(?P<number>[1-9]\d*))?$`)
var makeAssignmentFormat = `(?m)^(?:export\s+)?%s\s*(?::=|\?=|=)\s*(?P<value>[^#\n]+)`

const maxCRDResults = 100

// CRDMatch is a resolved CRD identity, optionally pinned to the API version
// requested by the caller.
type CRDMatch struct {
	ResourceSummary
	RequestedAPIVersion string `json:"requested_api_version,omitempty"`
}

// ProviderCRDTools ports okf-crossplane-v2's provider_crd_tools.py: the five
// tools that search and fetch Crossplane provider CRDs, examples, and
// Terraform docs directly from GitHub.
type ProviderCRDTools struct {
	catalog      sourceCatalog
	githubRawURL string
	timeout      time.Duration
	cache        *ttlCache
	token        string
	sourceCache  *GitSourceCache
	httpClient   *http.Client
}

// ProviderCRDToolsOptions configures a ProviderCRDTools.
type ProviderCRDToolsOptions struct {
	GitHubRawURL string // default: https://raw.githubusercontent.com
	Timeout      time.Duration
	Cache        *ttlCache
	Token        string
	SourceCache  *GitSourceCache
}

// NewProviderCRDTools returns tools backed by catalog for CRD search and
// definition lookups.
func NewProviderCRDTools(catalog sourceCatalog, opts ProviderCRDToolsOptions) *ProviderCRDTools {
	rawURL := opts.GitHubRawURL
	if rawURL == "" {
		rawURL = "https://raw.githubusercontent.com"
	}
	cache := opts.Cache
	if cache == nil {
		cache = newTTLCache(300*time.Second, 512)
	}
	return &ProviderCRDTools{
		catalog:      catalog,
		githubRawURL: strings.TrimRight(rawURL, "/"),
		timeout:      opts.Timeout,
		cache:        cache,
		token:        opts.Token,
		sourceCache:  opts.SourceCache,
		httpClient:   &http.Client{},
	}
}

// SearchOutput is the result of Search.
type SearchOutput struct {
	ProviderName    string            `json:"provider_name"`
	ProviderVersion string            `json:"provider_version"`
	CRDSearchTerm   string            `json:"crd_search_term"`
	Count           int               `json:"count"`
	Truncated       bool              `json:"truncated"`
	CRDs            []ResourceSummary `json:"crds"`
}

// Search finds CRDs matching crdSearchTerm within one explicit provider
// package version.
func (p *ProviderCRDTools) Search(ctx context.Context, providerName, providerVersion, crdSearchTerm string) (SearchOutput, error) {
	pattern := strings.TrimSpace(crdSearchTerm)
	if pattern == "" {
		pattern = "*"
	}

	result, err := p.catalog.SearchResources(ctx, providerName, pattern, providerVersion, 500)
	if err != nil {
		return SearchOutput{}, err
	}

	var filtered []ResourceSummary
	for _, r := range result.Resources {
		if !isProviderConfigUsage(r.Kind) {
			filtered = append(filtered, r)
		}
	}

	truncated := len(filtered) > maxCRDResults
	if len(filtered) > maxCRDResults {
		filtered = filtered[:maxCRDResults]
	}

	return SearchOutput{
		ProviderName:    result.Provider,
		ProviderVersion: result.Version,
		CRDSearchTerm:   result.Pattern,
		Count:           len(filtered),
		Truncated:       truncated,
		CRDs:            filtered,
	}, nil
}

// DefinitionOutput is the result of GetDefinition.
type DefinitionOutput struct {
	ProviderName     string   `json:"provider_name"`
	ProviderVersion  string   `json:"provider_version"`
	CRD              CRDMatch `json:"crd"`
	DefinitionFormat string   `json:"definition_format"`
	Definition       string   `json:"definition"`
	DefinitionPath   string   `json:"definition_path,omitempty"`
}

// GetDefinition returns one provider CRD definition as YAML from an
// explicit package version, optionally narrowed to a dotted subtree path.
func (p *ProviderCRDTools) GetDefinition(ctx context.Context, providerName, providerVersion, crdName, path string) (DefinitionOutput, error) {
	provider, version, crd, err := p.resolveResource(ctx, providerName, providerVersion, crdName)
	if err != nil {
		return DefinitionOutput{}, err
	}

	result, err := p.catalog.GetDefinitions(ctx, provider, crd.Group+"/"+crd.Kind, version, path)
	if err != nil {
		return DefinitionOutput{}, err
	}

	out := DefinitionOutput{
		ProviderName:     provider,
		ProviderVersion:  version,
		CRD:              crd,
		DefinitionFormat: result.DefinitionFormat,
		Definition:       result.Definition,
	}
	if path != "" {
		out.DefinitionPath = path
	}
	return out, nil
}

// ExampleRef is one example YAML document matching a CRD.
type ExampleRef struct {
	Repository      string `json:"repository"`
	Ref             string `json:"ref"`
	Path            string `json:"path"`
	Generated       bool   `json:"generated"`
	DocumentIndexes []int  `json:"document_indexes,omitempty"`
}

// ExamplesOutput is the result of GetExamples.
type ExamplesOutput struct {
	ProviderName    string       `json:"provider_name"`
	ProviderVersion string       `json:"provider_version"`
	CRD             CRDMatch     `json:"crd"`
	Examples        []ExampleRef `json:"examples"`
}

// GetExamples locates example YAML documents matching a CRD, from an
// immutable provider source snapshot.
func (p *ProviderCRDTools) GetExamples(ctx context.Context, providerName, providerVersion, crdName string) (ExamplesOutput, error) {
	provider, version, crd, err := p.resolveResource(ctx, providerName, providerVersion, crdName)
	if err != nil {
		return ExamplesOutput{}, err
	}
	source := ProviderSource{Repository: provider, Ref: version}

	apiVersion, err := resourceAPIVersion(crd)
	if err != nil {
		return ExamplesOutput{}, err
	}

	var examples []ExampleRef
	if p.sourceCache != nil {
		examples, err = p.sourceCacheExamples(ctx, source, crd, apiVersion)
	} else {
		examples, err = p.candidateExamples(ctx, source, crd, apiVersion)
	}
	if err != nil {
		return ExamplesOutput{}, err
	}
	if len(examples) == 0 {
		target := fmt.Sprintf("%s/%s/%s", crd.Group, apiVersion, crd.Kind)
		return ExamplesOutput{}, providerToolErrorf("no examples found in %s@%s. No example document matches %s", source.Repository, source.Ref, target)
	}

	return ExamplesOutput{
		ProviderName:    provider,
		ProviderVersion: version,
		CRD:             crd,
		Examples:        examples,
	}, nil
}

type exampleInventoryEntry struct {
	path       string
	generated  bool
	apiVersion string
	kind       string
	docIndex   int
}

func (p *ProviderCRDTools) sourceCacheExamples(ctx context.Context, source ProviderSource, crd CRDMatch, apiVersion string) ([]ExampleRef, error) {
	inventory, err := getOrLoad(p.cache, newCacheKey("provider-example-inventory", source.Repository, source.Ref), immutableSourceTTL, func() ([]exampleInventoryEntry, error) {
		return p.sourceCacheExampleInventory(ctx, source)
	})
	if err != nil {
		return nil, err
	}

	targetAPIVersion := crd.Group + "/" + apiVersion
	type matchKey struct {
		path      string
		generated bool
	}
	matches := map[matchKey][]int{}
	var order []matchKey
	for _, entry := range inventory {
		if entry.apiVersion != targetAPIVersion || entry.kind != crd.Kind {
			continue
		}
		key := matchKey{entry.path, entry.generated}
		if _, seen := matches[key]; !seen {
			order = append(order, key)
		}
		matches[key] = append(matches[key], entry.docIndex)
	}

	sort.Slice(order, func(i, j int) bool {
		if order[i].path != order[j].path {
			return order[i].path < order[j].path
		}
		return !order[i].generated && order[j].generated
	})

	examples := make([]ExampleRef, 0, len(order))
	for _, key := range order {
		examples = append(examples, ExampleRef{
			Repository:      source.Repository,
			Ref:             source.Ref,
			Path:            key.path,
			Generated:       key.generated,
			DocumentIndexes: matches[key],
		})
	}
	return examples, nil
}

func (p *ProviderCRDTools) sourceCacheExampleInventory(ctx context.Context, source ProviderSource) ([]exampleInventoryEntry, error) {
	var inventory []exampleInventoryEntry
	for _, prefixed := range []struct {
		prefix    string
		generated bool
	}{
		{"examples/", false},
		{"examples-generated/", true},
	} {
		paths, err := p.sourceCache.ListFiles(ctx, source.Repository, source.Ref, prefixed.prefix)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			if !strings.HasSuffix(path, ".yaml") && !strings.HasSuffix(path, ".yml") {
				continue
			}
			content, err := p.sourceCache.ReadFile(ctx, source.Repository, source.Ref, path)
			if err != nil {
				return nil, err
			}

			decoder := yaml.NewDecoder(strings.NewReader(string(content)))
			for index := 0; ; index++ {
				var doc struct {
					APIVersion string `yaml:"apiVersion"`
					Kind       string `yaml:"kind"`
				}
				if err := decoder.Decode(&doc); err != nil {
					if err == io.EOF {
						break
					}
					// Matches the Python original, which skips documents it
					// cannot parse rather than failing the whole inventory.
					break
				}
				if doc.APIVersion == "" || doc.Kind == "" {
					continue
				}
				inventory = append(inventory, exampleInventoryEntry{
					path:       path,
					generated:  prefixed.generated,
					apiVersion: doc.APIVersion,
					kind:       doc.Kind,
					docIndex:   index,
				})
			}
		}
	}
	return inventory, nil
}

func (p *ProviderCRDTools) candidateExamples(ctx context.Context, source ProviderSource, crd CRDMatch, apiVersion string) ([]ExampleRef, error) {
	service, err := resourceService(crd)
	if err != nil {
		return nil, err
	}
	scope := resourceScope(crd)
	kindDir, err := kindDirectory(crd.Kind)
	if err != nil {
		return nil, err
	}
	filename := kindDir + ".yaml"

	type candidate struct {
		generated bool
		path      string
	}
	candidates := []candidate{
		{true, fmt.Sprintf("examples-generated/%s/%s/%s/%s", scope, service, apiVersion, filename)},
		{false, fmt.Sprintf("examples/%s/%s/%s/%s", service, scope, apiVersion, filename)},
		{false, fmt.Sprintf("examples/%s/%s/%s/%s", kindDir, scope, apiVersion, filename)},
		{false, fmt.Sprintf("examples/%s/%s", kindDir, filename)},
		{false, fmt.Sprintf("examples/%s/%s/%s", scope, service, filename)},
	}
	if strings.EqualFold(crd.Kind, "providerconfig") {
		candidates = append(candidates, candidate{false, fmt.Sprintf("examples/%s/%s/config.yaml", scope, service)})
	}

	var examples []ExampleRef
	for _, c := range candidates {
		exists, err := p.githubFileExists(ctx, source.Repository, source.Ref, c.path)
		if err != nil {
			return nil, err
		}
		if exists {
			examples = append(examples, ExampleRef{Repository: source.Repository, Ref: source.Ref, Path: c.path, Generated: c.generated})
		}
	}
	return examples, nil
}

// TerraformDocsOutput is the result of GetTerraformDocs.
type TerraformDocsOutput struct {
	ProviderName          string   `json:"provider_name"`
	ProviderVersion       string   `json:"provider_version"`
	CRD                   CRDMatch `json:"crd"`
	TerraformResourceName string   `json:"terraform_resource_name"`
	Repository            string   `json:"repository"`
	Ref                   string   `json:"ref"`
	Path                  string   `json:"path"`
	Content               string   `json:"content"`
}

// GetTerraformDocs returns Terraform documentation content and source
// metadata for an Upjet-generated CRD.
func (p *ProviderCRDTools) GetTerraformDocs(ctx context.Context, providerName, providerVersion, crdName string) (TerraformDocsOutput, error) {
	provider, version, crd, err := p.resolveResource(ctx, providerName, providerVersion, crdName)
	if err != nil {
		return TerraformDocsOutput{}, err
	}
	source := ProviderSource{Repository: provider, Ref: version}

	makefile, err := p.readGithubText(ctx, source.Repository, source.Ref, "Makefile")
	if err != nil {
		return TerraformDocsOutput{}, err
	}

	terraformRepoURL, err := makeVariable(makefile, "TERRAFORM_PROVIDER_REPO")
	if err != nil {
		return TerraformDocsOutput{}, err
	}
	terraformRepository, err := githubRepositoryFromURL(terraformRepoURL)
	if err != nil {
		return TerraformDocsOutput{}, err
	}
	terraformVersion, err := makeVariable(makefile, "TERRAFORM_PROVIDER_VERSION")
	if err != nil {
		return TerraformDocsOutput{}, err
	}
	terraformSource, err := makeVariable(makefile, "TERRAFORM_PROVIDER_SOURCE")
	if err != nil {
		return TerraformDocsOutput{}, err
	}
	docsPath, err := makeVariable(makefile, "TERRAFORM_DOCS_PATH")
	if err != nil {
		return TerraformDocsOutput{}, err
	}

	terraformResource, err := p.terraformResourceName(ctx, source, crd)
	if err != nil {
		return TerraformDocsOutput{}, err
	}

	sourceParts := strings.Split(terraformSource, "/")
	providerPrefix := sourceParts[len(sourceParts)-1]
	docsResource := strings.TrimPrefix(terraformResource, providerPrefix+"_")
	docsRef := versionTag(terraformVersion)
	fullDocsPath := strings.TrimRight(docsPath, "/") + "/" + docsResource + ".html.markdown"

	content, err := p.readGithubText(ctx, terraformRepository, docsRef, fullDocsPath)
	if err != nil {
		return TerraformDocsOutput{}, err
	}

	return TerraformDocsOutput{
		ProviderName:          provider,
		ProviderVersion:       version,
		CRD:                   crd,
		TerraformResourceName: terraformResource,
		Repository:            terraformRepository,
		Ref:                   docsRef,
		Path:                  fullDocsPath,
		Content:               content,
	}, nil
}

func (p *ProviderCRDTools) terraformResourceName(ctx context.Context, source ProviderSource, crd CRDMatch) (string, error) {
	service, err := resourceService(crd)
	if err != nil {
		return "", err
	}
	kindDir, err := kindDirectory(crd.Kind)
	if err != nil {
		return "", err
	}
	controllerPath := fmt.Sprintf("internal/controller/%s/%s/%s/zz_controller.go", resourceScope(crd), service, kindDir)

	controller, err := p.readGithubText(ctx, source.Repository, source.Ref, controllerPath)
	if err != nil {
		return "", err
	}

	pattern := regexp.MustCompile(`o\.Provider\.Resources\["([^"]+)"\]`)
	found := pattern.FindAllStringSubmatch(controller, -1)
	if len(found) == 0 {
		return "", providerToolErrorf("terraform mapping not found in %s@%s:%s", source.Repository, source.Ref, controllerPath)
	}
	unique := map[string]bool{}
	for _, m := range found {
		unique[m[1]] = true
	}
	if len(unique) > 1 {
		return "", providerToolErrorf("multiple Terraform mappings found in %s@%s:%s", source.Repository, source.Ref, controllerPath)
	}
	return found[0][1], nil
}

func (p *ProviderCRDTools) resolveResource(ctx context.Context, providerName, providerVersion, crdName string) (provider, version string, crd CRDMatch, err error) {
	group, apiVersion, kind, err := parseCRDName(crdName)
	if err != nil {
		return "", "", CRDMatch{}, err
	}
	pattern := kind
	if group != "" {
		pattern = group + "/" + kind
	}

	result, err := p.catalog.SearchResources(ctx, providerName, pattern, providerVersion, 500)
	if err != nil {
		return "", "", CRDMatch{}, err
	}

	var matches []CRDMatch
	for _, r := range result.Resources {
		if isProviderConfigUsage(r.Kind) {
			continue
		}
		if !strings.EqualFold(r.Kind, kind) {
			continue
		}
		if group != "" && !strings.EqualFold(r.Group, group) {
			continue
		}
		if apiVersion != "" && !containsFold(r.Versions, apiVersion) {
			continue
		}
		match := CRDMatch{ResourceSummary: r}
		if apiVersion != "" {
			match.RequestedAPIVersion = apiVersion
		}
		matches = append(matches, match)
	}

	if len(matches) == 0 {
		return "", "", CRDMatch{}, providerToolErrorf("CRD %q was not found in %s@%s", crdName, result.Provider, result.Version)
	}
	if len(matches) > 1 {
		limit := min(len(matches), 10)
		choices := make([]string, limit)
		for i := range limit {
			choices[i] = matches[i].Group + "/" + matches[i].Kind
		}
		return "", "", CRDMatch{}, providerToolErrorf("CRD %q is ambiguous; use group/version/kind. Matches: %s", crdName, strings.Join(choices, ", "))
	}
	return result.Provider, result.Version, matches[0], nil
}

func parseCRDName(crdName string) (group, apiVersion, kind string, err error) {
	value := strings.TrimSpace(crdName)
	if value == "" {
		return "", "", "", providerToolErrorf("crd_name must not be empty")
	}

	apiVersionLine := regexp.MustCompile(`(?m)^apiVersion:\s*(\S+)\s*$`).FindStringSubmatch(value)
	kindLine := regexp.MustCompile(`(?m)^kind:\s*(\S+)\s*$`).FindStringSubmatch(value)
	if apiVersionLine != nil && kindLine != nil {
		idx := strings.LastIndex(apiVersionLine[1], "/")
		if idx < 0 {
			return "", "", "", providerToolErrorf("apiVersion must contain a group and version")
		}
		return apiVersionLine[1][:idx], apiVersionLine[1][idx+1:], kindLine[1], nil
	}

	parts := strings.Split(value, "/")
	switch len(parts) {
	case 1:
		return "", "", parts[0], nil
	case 2:
		return parts[0], "", parts[1], nil
	case 3:
		return parts[0], parts[1], parts[2], nil
	default:
		return "", "", "", providerToolErrorf("crd_name must be kind, group/kind, group/version/kind, or YAML with apiVersion and kind")
	}
}

func resourceAPIVersion(crd CRDMatch) (string, error) {
	if crd.RequestedAPIVersion != "" {
		return crd.RequestedAPIVersion, nil
	}
	if len(crd.Versions) > 0 {
		best := crd.Versions[0]
		bestKey := kubernetesAPIVersionKey(best)
		for _, v := range crd.Versions[1:] {
			if key := kubernetesAPIVersionKey(v); compareVersionKey(key, bestKey) > 0 {
				best, bestKey = v, key
			}
		}
		return best, nil
	}
	if crd.StorageVersion != "" {
		return crd.StorageVersion, nil
	}
	return "", providerToolErrorf("CRD does not expose an API version")
}

type versionKey struct{ major, stability, number int }

func compareVersionKey(a, b versionKey) int {
	switch {
	case a.major != b.major:
		return a.major - b.major
	case a.stability != b.stability:
		return a.stability - b.stability
	default:
		return a.number - b.number
	}
}

func kubernetesAPIVersionKey(version string) versionKey {
	match := kubernetesAPIVersion.FindStringSubmatch(version)
	if match == nil {
		return versionKey{}
	}
	major, _ := strconv.Atoi(match[1])
	stability := 3
	switch match[2] {
	case "alpha":
		stability = 1
	case "beta":
		stability = 2
	}
	number := 0
	if match[3] != "" {
		number, _ = strconv.Atoi(match[3])
	}
	return versionKey{major: major, stability: stability, number: number}
}

func resourceService(crd CRDMatch) (string, error) {
	service, _, _ := strings.Cut(crd.Group, ".")
	if service == "" {
		return "", providerToolErrorf("CRD group does not contain a provider service")
	}
	return service, nil
}

func resourceScope(crd CRDMatch) string {
	if strings.EqualFold(crd.Scope, "namespaced") {
		return "namespaced"
	}
	return "cluster"
}

func isProviderConfigUsage(kind string) bool {
	return strings.EqualFold(kind, "providerconfigusage")
}

func kindDirectory(kind string) (string, error) {
	var sb strings.Builder
	for _, r := range strings.ToLower(kind) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "", providerToolErrorf("CRD kind cannot be converted to a source path")
	}
	return sb.String(), nil
}

func makeVariable(makefile, name string) (string, error) {
	pattern := regexp.MustCompile(fmt.Sprintf(makeAssignmentFormat, regexp.QuoteMeta(name)))
	match := pattern.FindStringSubmatch(makefile)
	if match == nil {
		return "", providerToolErrorf("%s was not found in the provider Makefile", name)
	}
	value := strings.Trim(strings.TrimSpace(match[1]), `"'`)
	if value == "" || strings.Contains(value, "$") {
		return "", providerToolErrorf("%s is empty or requires Make variable expansion", name)
	}
	return value, nil
}

func githubRepositoryFromURL(rawURL string) (string, error) {
	value := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(rawURL), ".git"), "/")
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "git@github.com:"} {
		if repo, ok := strings.CutPrefix(value, prefix); ok {
			if strings.Count(repo, "/") == 1 {
				return repo, nil
			}
		}
	}
	return "", providerToolErrorf("unsupported GitHub repository URL: %s", rawURL)
}

func versionTag(version string) string {
	if strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}

func containsFold(values []string, target string) bool {
	for _, v := range values {
		if strings.EqualFold(v, target) {
			return true
		}
	}
	return false
}

func (p *ProviderCRDTools) readGithubFile(ctx context.Context, repository, ref, path string) ([]byte, error) {
	if p.sourceCache != nil {
		data, err := p.sourceCache.ReadFile(ctx, repository, ref, path)
		if err != nil {
			if _, ok := errors.AsType[*FileNotFoundError](err); ok {
				return nil, &SourceFileNotFound{Path: path}
			}
			return nil, err
		}
		return data, nil
	}

	return getOrLoad(p.cache, newCacheKey("github-raw", repository, ref, path), immutableSourceTTL, func() ([]byte, error) {
		return p.fetchGithubFile(ctx, repository, ref, path)
	})
}

func (p *ProviderCRDTools) fetchGithubFile(ctx context.Context, repository, ref, path string) ([]byte, error) {
	target := fmt.Sprintf("%s/%s/%s/%s", p.githubRawURL, repository, url.PathEscape(ref), pathEscapeKeepSlashes(path))

	reqCtx := ctx
	if p.timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(ctx, p.timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "okf-mcp/1.0")
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, providerToolErrorf("GitHub source request failed: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, providerToolErrorf("GitHub source request failed: %v", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &SourceFileNotFound{Path: target}
	}
	if resp.StatusCode >= 300 {
		detail := string(data)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return nil, providerToolErrorf("GitHub source returned HTTP %d: %s", resp.StatusCode, detail)
	}
	return data, nil
}

func (p *ProviderCRDTools) readGithubText(ctx context.Context, repository, ref, path string) (string, error) {
	data, err := p.readGithubFile(ctx, repository, ref, path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (p *ProviderCRDTools) githubFileExists(ctx context.Context, repository, ref, path string) (bool, error) {
	_, err := p.readGithubFile(ctx, repository, ref, path)
	if err == nil {
		return true, nil
	}
	if _, ok := errors.AsType[*SourceFileNotFound](err); ok {
		return false, nil
	}
	return false, err
}
