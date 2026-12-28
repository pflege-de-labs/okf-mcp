package crossplanepack

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

// GitHubSourceError is raised when an OSS GitHub source cannot satisfy a
// request.
type GitHubSourceError struct{ msg string }

func (e *GitHubSourceError) Error() string { return e.msg }

func githubSourceErrorf(format string, args ...any) error {
	return &GitHubSourceError{msg: fmt.Sprintf(format, args...)}
}

// SourceReference names the canonical OSS GitHub repository backing a
// package name.
type SourceReference struct {
	Repository string
}

var semverPattern = regexp.MustCompile(
	`^v?(?P<major>0|[1-9]\d*)\.` +
		`(?P<minor>0|[1-9]\d*)\.` +
		`(?P<patch>0|[1-9]\d*)` +
		`(?:-(?P<prerelease>[0-9A-Za-z.-]+))?` +
		`(?:\+[0-9A-Za-z.-]+)?$`,
)

// sourceAliases maps Upbound-managed package names to the OSS GitHub
// repository that carries the same CRDs.
var sourceAliases = map[string]string{
	"upbound/provider-aws":    "crossplane-contrib/provider-upjet-aws",
	"upbound/provider-aws-s3": "crossplane-contrib/provider-upjet-aws",
	"upbound/provider-azure":  "crossplane-contrib/provider-upjet-azure",
	"upbound/provider-gcp":    "crossplane-contrib/provider-upjet-gcp",
	"provider-upjet-aws":      "crossplane-contrib/provider-upjet-aws",
	"provider-aws-s3":         "crossplane-contrib/provider-upjet-aws",
	"provider-upjet-azure":    "crossplane-contrib/provider-upjet-azure",
	"provider-upjet-gcp":      "crossplane-contrib/provider-upjet-gcp",
}

const recentVersionLimit = 10

// resource is a fully resolved CRD, including its raw definition. Search
// results only expose ResourceSummary(); GetDefinitions needs the full
// record.
type resource struct {
	Group          string
	Kind           string
	Versions       []string
	StorageVersion string
	Scope          string
	DefinitionYAML string
}

func (r resource) summary() ResourceSummary {
	return ResourceSummary{
		Group:          r.Group,
		Kind:           r.Kind,
		Versions:       r.Versions,
		StorageVersion: r.StorageVersion,
		Scope:          r.Scope,
	}
}

// ResourceSummary is the public shape of a matched CRD.
type ResourceSummary struct {
	Group          string   `json:"group"`
	Kind           string   `json:"kind"`
	Versions       []string `json:"versions"`
	StorageVersion string   `json:"storage_version"`
	Scope          string   `json:"scope"`
}

// VersionsResult is the result of resolving a package name's versions.
type VersionsResult struct {
	Provider string          `json:"provider"`
	Versions VersionsSummary `json:"versions"`
}

// VersionsSummary is the "versions" object within a VersionsResult.
type VersionsSummary struct {
	Latest      string   `json:"latest"`
	Recent      []string `json:"recent"`
	StableCount int      `json:"stable_count"`
	TagCount    int      `json:"tag_count"`
}

// SearchResourcesResult is the result of a CRD search within one provider
// version.
type SearchResourcesResult struct {
	Provider  string
	Version   string
	Pattern   string
	Count     int
	Truncated bool
	Resources []ResourceSummary
}

// DefinitionsResult is a single CRD's definition YAML.
type DefinitionsResult struct {
	Provider         string
	Version          string
	DefinitionFormat string
	Definition       string
}

// GitHubSourceClient retrieves OSS Crossplane package versions and CRDs from
// GitHub, implementing the sourceCatalog interface used by ProviderCRDTools.
type GitHubSourceClient struct {
	baseURL     string
	timeout     time.Duration
	cache       *ttlCache
	token       string
	sourceCache *GitSourceCache
	httpClient  *http.Client
}

// GitHubSourceOptions configures a GitHubSourceClient.
type GitHubSourceOptions struct {
	BaseURL     string // default: https://api.github.com
	Timeout     time.Duration
	Cache       *ttlCache
	Token       string
	SourceCache *GitSourceCache
}

// NewGitHubSourceClient returns a client per opts.
func NewGitHubSourceClient(opts GitHubSourceOptions) *GitHubSourceClient {
	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = "https://api.github.com"
	}
	cache := opts.Cache
	if cache == nil {
		cache = newTTLCache(300*time.Second, 512)
	}
	return &GitHubSourceClient{
		baseURL:     strings.TrimRight(baseURL, "/"),
		timeout:     opts.Timeout,
		cache:       cache,
		token:       opts.Token,
		sourceCache: opts.SourceCache,
		httpClient:  &http.Client{},
	}
}

// GetVersions resolves name to an OSS source and lists its available
// versions.
func (c *GitHubSourceClient) GetVersions(ctx context.Context, name string) (VersionsResult, error) {
	source, err := c.ResolveSource(name)
	if err != nil {
		return VersionsResult{}, err
	}
	return getOrLoad(c.cache, newCacheKey("versions", source.Repository), -1, func() (VersionsResult, error) {
		return c.getVersions(ctx, source.Repository)
	})
}

func (c *GitHubSourceClient) getVersions(ctx context.Context, repository string) (VersionsResult, error) {
	tags, err := c.listTags(ctx, repository)
	if err != nil {
		return VersionsResult{}, err
	}

	type stableTag struct {
		name  string
		major int
		minor int
		patch int
	}
	var stable []stableTag
	for _, tag := range tags {
		if major, minor, patch, ok := semverKey(tag.Name); ok {
			stable = append(stable, stableTag{tag.Name, major, minor, patch})
		}
	}
	sort.SliceStable(stable, func(i, j int) bool {
		a, b := stable[i], stable[j]
		if a.major != b.major {
			return a.major > b.major
		}
		if a.minor != b.minor {
			return a.minor > b.minor
		}
		return a.patch > b.patch
	})

	result := VersionsResult{
		Provider: repository,
		Versions: VersionsSummary{StableCount: len(stable), TagCount: len(tags)},
	}
	if len(stable) > 0 {
		result.Versions.Latest = stable[0].name
	}
	for i, tag := range stable {
		if i >= recentVersionLimit {
			break
		}
		result.Versions.Recent = append(result.Versions.Recent, tag.name)
	}
	return result, nil
}

// SearchResources searches for CRDs matching pattern within one provider
// version.
func (c *GitHubSourceClient) SearchResources(ctx context.Context, provider, pattern, version string, limit int) (SearchResourcesResult, error) {
	if limit < 1 || limit > 500 {
		return SearchResourcesResult{}, githubSourceErrorf("limit must be between 1 and 500")
	}
	source, err := c.ResolveSource(provider)
	if err != nil {
		return SearchResourcesResult{}, err
	}
	return getOrLoad(c.cache, newCacheKey("crd-search", source.Repository, pattern, version, limit), sourceTTL(version), func() (SearchResourcesResult, error) {
		return c.searchResources(ctx, source.Repository, pattern, version, limit)
	})
}

func (c *GitHubSourceClient) searchResources(ctx context.Context, repository, pattern, version string, limit int) (SearchResourcesResult, error) {
	selectedVersion, err := c.selectVersion(ctx, repository, version)
	if err != nil {
		return SearchResourcesResult{}, err
	}
	normalizedPattern := strings.TrimSpace(pattern)
	if normalizedPattern == "" {
		normalizedPattern = "*"
	}

	resources, err := c.resources(ctx, repository, selectedVersion, normalizedPattern)
	if err != nil {
		return SearchResourcesResult{}, err
	}

	var matches []resource
	for _, r := range resources {
		if resourceMatches(r, normalizedPattern) {
			matches = append(matches, r)
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if !strings.EqualFold(matches[i].Group, matches[j].Group) {
			return strings.ToLower(matches[i].Group) < strings.ToLower(matches[j].Group)
		}
		return strings.ToLower(matches[i].Kind) < strings.ToLower(matches[j].Kind)
	})

	truncated := len(matches) > limit
	if len(matches) > limit {
		matches = matches[:limit]
	}
	summaries := make([]ResourceSummary, len(matches))
	for i, m := range matches {
		summaries[i] = m.summary()
	}

	return SearchResourcesResult{
		Provider:  repository,
		Version:   selectedVersion,
		Pattern:   normalizedPattern,
		Count:     len(summaries),
		Truncated: truncated,
		Resources: summaries,
	}, nil
}

// GetDefinitions returns the YAML definition for resourceName (an identity
// such as "group/kind"), optionally narrowed to a dotted subtree path.
func (c *GitHubSourceClient) GetDefinitions(ctx context.Context, provider, resourceName, version, path string) (DefinitionsResult, error) {
	source, err := c.ResolveSource(provider)
	if err != nil {
		return DefinitionsResult{}, err
	}
	return getOrLoad(c.cache, newCacheKey("crd-definition", source.Repository, resourceName, version, path), sourceTTL(version), func() (DefinitionsResult, error) {
		return c.getDefinitions(ctx, source.Repository, resourceName, version, path)
	})
}

func (c *GitHubSourceClient) getDefinitions(ctx context.Context, repository, resourceName, version, path string) (DefinitionsResult, error) {
	selectedVersion, err := c.selectVersion(ctx, repository, version)
	if err != nil {
		return DefinitionsResult{}, err
	}

	resources, err := c.resources(ctx, repository, selectedVersion, "*")
	if err != nil {
		return DefinitionsResult{}, err
	}

	var matches []resource
	for _, r := range resources {
		if resourceMatches(r, resourceName) {
			matches = append(matches, r)
		}
	}
	if len(matches) == 0 {
		return DefinitionsResult{}, githubSourceErrorf("resource %q was not found in %s@%s", resourceName, repository, selectedVersion)
	}
	if len(matches) > 1 {
		return DefinitionsResult{}, githubSourceErrorf("resource %q is ambiguous", resourceName)
	}

	definition := matches[0].DefinitionYAML
	if path != "" {
		var doc any
		if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
			return DefinitionsResult{}, fmt.Errorf("parse CRD definition: %w", err)
		}
		selected, err := selectPath(doc, path)
		if err != nil {
			return DefinitionsResult{}, err
		}
		out, err := yaml.Marshal(selected)
		if err != nil {
			return DefinitionsResult{}, fmt.Errorf("marshal selected path: %w", err)
		}
		definition = string(out)
	}

	return DefinitionsResult{
		Provider:         repository,
		Version:          selectedVersion,
		DefinitionFormat: "yaml",
		Definition:       definition,
	}, nil
}

// ResolveSource maps a short package name, account/package reference, or
// full xpkg reference to the canonical OSS GitHub repository.
func (c *GitHubSourceClient) ResolveSource(name string) (SourceReference, error) {
	normalized, err := normalizePackageName(name)
	if err != nil {
		return SourceReference{}, err
	}
	if repository, ok := sourceAliases[normalized]; ok {
		return SourceReference{Repository: repository}, nil
	}
	if strings.HasPrefix(normalized, "upbound/") {
		return SourceReference{}, githubSourceErrorf("no OSS GitHub source mapping is configured for %q", name)
	}
	if strings.Contains(normalized, "/") {
		return SourceReference{Repository: normalized}, nil
	}
	return SourceReference{Repository: "crossplane-contrib/" + normalized}, nil
}

func normalizePackageName(name string) (string, error) {
	value := strings.TrimPrefix(strings.TrimSpace(name), "xpkg.upbound.io/")
	value, _, _ = strings.Cut(value, "@")
	if idx := strings.LastIndex(value, ":"); idx >= 0 {
		value = value[:idx]
	}
	if value == "" || strings.Count(value, "/") > 1 {
		return "", githubSourceErrorf("name must be a repository or package reference, got %q", name)
	}
	return value, nil
}

func (c *GitHubSourceClient) selectVersion(ctx context.Context, repository, version string) (string, error) {
	requested := strings.TrimSpace(version)
	if requested != "" && !strings.EqualFold(requested, "latest") {
		if c.sourceCache != nil {
			// The shallow clone resolves and validates this exact Git tag.
			return requested, nil
		}
		tags, err := c.listTags(ctx, repository)
		if err != nil {
			return "", err
		}
		for _, tag := range tags {
			if tag.Name == requested {
				return requested, nil
			}
		}
		return "", githubSourceErrorf("version %q is not an OSS GitHub tag for %s", requested, repository)
	}

	result, err := c.getVersions(ctx, repository)
	if err != nil {
		return "", err
	}
	if result.Versions.Latest == "" {
		return "", githubSourceErrorf("no stable version found for %s", repository)
	}
	return result.Versions.Latest, nil
}

type githubTag struct {
	Name   string
	Commit string
}

func (c *GitHubSourceClient) listTags(ctx context.Context, repository string) ([]githubTag, error) {
	return getOrLoad(c.cache, newCacheKey("github-tags", repository), -1, func() ([]githubTag, error) {
		return c.fetchTags(ctx, repository)
	})
}

func (c *GitHubSourceClient) fetchTags(ctx context.Context, repository string) ([]githubTag, error) {
	var tags []githubTag
	for page := 1; ; page++ {
		var payload []struct {
			Name   string `json:"name"`
			Commit struct {
				SHA string `json:"sha"`
			} `json:"commit"`
		}
		if err := c.requestJSON(ctx, fmt.Sprintf("/repos/%s/tags", repository), url.Values{
			"per_page": {"100"},
			"page":     {strconv.Itoa(page)},
		}, &payload); err != nil {
			return nil, err
		}
		for _, item := range payload {
			if item.Name != "" && item.Commit.SHA != "" {
				tags = append(tags, githubTag{Name: item.Name, Commit: item.Commit.SHA})
			}
		}
		if len(payload) < 100 {
			return tags, nil
		}
	}
}

// resources returns every CRD in repository@ref, using the local Git
// snapshot cache when configured, otherwise the GitHub tree API. pattern
// narrows the local-cache scan only (a cheap filename pre-filter); the
// GitHub-API path always returns the full inventory, matching the Python
// original.
func (c *GitHubSourceClient) resources(ctx context.Context, repository, ref, pattern string) ([]resource, error) {
	return getOrLoad(c.cache, newCacheKey("crd-inventory", repository, ref, pattern), immutableSourceTTL, func() ([]resource, error) {
		if c.sourceCache != nil {
			return c.fetchLocalResources(ctx, repository, ref, pattern)
		}
		return c.fetchResources(ctx, repository, ref)
	})
}

func (c *GitHubSourceClient) fetchResources(ctx context.Context, repository, ref string) ([]resource, error) {
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := c.requestJSON(ctx, fmt.Sprintf("/repos/%s/git/trees/%s", repository, url.PathEscape(ref)), url.Values{"recursive": {"1"}}, &tree); err != nil {
		return nil, err
	}

	var paths []string
	for _, entry := range tree.Tree {
		if entry.Type == "blob" && strings.HasPrefix(entry.Path, "package/crds/") && (strings.HasSuffix(entry.Path, ".yaml") || strings.HasSuffix(entry.Path, ".yml")) {
			paths = append(paths, entry.Path)
		}
	}
	sort.Strings(paths)

	var resources []resource
	for _, path := range paths {
		content, err := c.readContents(ctx, repository, path, ref)
		if err != nil {
			return nil, err
		}
		if r, ok := crdFromYAML(content); ok {
			resources = append(resources, r)
		}
	}
	return resources, nil
}

func (c *GitHubSourceClient) fetchLocalResources(ctx context.Context, repository, ref, pattern string) ([]resource, error) {
	paths, err := c.sourceCache.ListFiles(ctx, repository, ref, "package/crds/")
	if err != nil {
		return nil, err
	}

	var resources []resource
	for _, path := range paths {
		if !strings.HasSuffix(path, ".yaml") && !strings.HasSuffix(path, ".yml") {
			continue
		}
		if !localCRDPathMightMatch(path, pattern) {
			continue
		}
		content, err := c.sourceCache.ReadFile(ctx, repository, ref, path)
		if err != nil {
			return nil, err
		}
		if r, ok := crdFromYAML(string(content)); ok {
			resources = append(resources, r)
		}
	}
	return resources, nil
}

func crdFromYAML(definitionYAML string) (resource, bool) {
	var doc struct {
		Kind string `yaml:"kind"`
		Spec struct {
			Group string `yaml:"group"`
			Scope string `yaml:"scope"`
			Names struct {
				Kind string `yaml:"kind"`
			} `yaml:"names"`
			Versions []struct {
				Name    string `yaml:"name"`
				Served  bool   `yaml:"served"`
				Storage bool   `yaml:"storage"`
			} `yaml:"versions"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(definitionYAML), &doc); err != nil {
		return resource{}, false
	}
	if doc.Kind != "CustomResourceDefinition" || doc.Spec.Names.Kind == "" {
		return resource{}, false
	}

	var served []string
	var storage string
	for _, v := range doc.Spec.Versions {
		if v.Served {
			served = append(served, v.Name)
		}
		if v.Storage {
			storage = v.Name
		}
	}

	return resource{
		Group:          doc.Spec.Group,
		Kind:           doc.Spec.Names.Kind,
		Versions:       served,
		StorageVersion: storage,
		Scope:          doc.Spec.Scope,
		DefinitionYAML: definitionYAML,
	}, true
}

func (c *GitHubSourceClient) readContents(ctx context.Context, repository, path, ref string) (string, error) {
	return getOrLoad(c.cache, newCacheKey("github-contents", repository, ref, path), immutableSourceTTL, func() (string, error) {
		return c.fetchContents(ctx, repository, path, ref)
	})
}

func (c *GitHubSourceClient) fetchContents(ctx context.Context, repository, path, ref string) (string, error) {
	var payload struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := c.requestJSON(ctx, fmt.Sprintf("/repos/%s/contents/%s", repository, pathEscapeKeepSlashes(path)), url.Values{"ref": {ref}}, &payload); err != nil {
		return "", err
	}
	if payload.Encoding != "base64" {
		return "", githubSourceErrorf("GitHub contents response does not contain base64 data")
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.Content)
	if err != nil {
		return "", githubSourceErrorf("GitHub contents response cannot be decoded")
	}
	return string(decoded), nil
}

func pathEscapeKeepSlashes(path string) string {
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

func (c *GitHubSourceClient) requestJSON(ctx context.Context, path string, query url.Values, out any) error {
	body, err := c.requestBytes(ctx, path, query, map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return githubSourceErrorf("GitHub API returned an invalid response: %v", err)
	}
	return nil
}

func (c *GitHubSourceClient) requestBytes(ctx context.Context, path string, query url.Values, headers map[string]string) ([]byte, error) {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "okf-mcp/1.0")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, githubSourceErrorf("GitHub API request failed: %v", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, githubSourceErrorf("GitHub API request failed: %v", err)
	}
	if resp.StatusCode >= 300 {
		detail := string(data)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return nil, githubSourceErrorf("GitHub API returned HTTP %d: %s", resp.StatusCode, detail)
	}
	return data, nil
}

// cacheKey builds a hashable cache key from heterogeneous parts, mirroring
// the tuple keys used by the Python FetchCache.
type cacheKey struct {
	parts [6]any
	n     int
}

func newCacheKey(parts ...any) cacheKey {
	var k cacheKey
	k.n = copy(k.parts[:], parts)
	return k
}

func sourceTTL(version string) time.Duration {
	if strings.EqualFold(strings.TrimSpace(version), "latest") {
		return -1
	}
	return immutableSourceTTL
}

func semverKey(version string) (major, minor, patch int, ok bool) {
	match := semverPattern.FindStringSubmatch(version)
	if match == nil {
		return 0, 0, 0, false
	}
	names := semverPattern.SubexpNames()
	values := map[string]string{}
	for i, name := range names {
		if name != "" {
			values[name] = match[i]
		}
	}
	if values["prerelease"] != "" {
		return 0, 0, 0, false
	}
	major, _ = strconv.Atoi(values["major"])
	minor, _ = strconv.Atoi(values["minor"])
	patch, _ = strconv.Atoi(values["patch"])
	return major, minor, patch, true
}

func resourceMatches(r resource, pattern string) bool {
	identities := []string{
		r.Kind,
		r.Group,
		r.Group + "/" + r.Kind,
		r.Kind + "." + r.Group,
	}
	for _, identity := range identities {
		if globMatch(pattern, identity) {
			return true
		}
	}
	return false
}

// localCRDPathMightMatch cheaply excludes generated CRD files that cannot
// satisfy simple queries, without parsing every file's YAML. Provider CRD
// filenames encode the group and plural kind, so a search for "*Bucket*"
// need not be scanned exhaustively. Patterns whose identities can't be
// represented by the filename fall back to a full scan.
func localCRDPathMightMatch(path, pattern string) bool {
	normalized := strings.ToLower(pattern)
	if normalized == "*" || strings.Contains(normalized, "?") {
		return true
	}
	if strings.Contains(normalized, ".") && !strings.Contains(normalized, "/") {
		return true
	}
	literal := strings.ReplaceAll(strings.ReplaceAll(normalized, "*", ""), "/", "_")
	if literal == "" {
		return true
	}
	return strings.Contains(strings.ToLower(path), literal)
}

var globCache = map[string]*regexp.Regexp{}

func globMatch(pattern, s string) bool {
	re, ok := globCache[pattern]
	if !ok {
		re = regexp.MustCompile("(?is)" + translateGlob(pattern))
		globCache[pattern] = re
	}
	return re.MatchString(s)
}

// translateGlob converts a shell-style glob (*, ?, [seq], [!seq]) to an
// anchored regexp, mirroring Python's fnmatch.translate closely enough for
// CRD identity matching.
func translateGlob(pattern string) string {
	var sb strings.Builder
	sb.WriteString("^")
	n := len(pattern)
	for i := 0; i < n; i++ {
		c := pattern[i]
		switch c {
		case '*':
			sb.WriteString(".*")
		case '?':
			sb.WriteString(".")
		case '[':
			j := i + 1
			if j < n && (pattern[j] == '!' || pattern[j] == '^') {
				j++
			}
			if j < n && pattern[j] == ']' {
				j++
			}
			for j < n && pattern[j] != ']' {
				j++
			}
			if j >= n {
				sb.WriteString(`\[`)
				continue
			}
			stuff := pattern[i+1 : j]
			stuff = strings.ReplaceAll(stuff, `\`, `\\`)
			i = j
			if len(stuff) > 0 && stuff[0] == '!' {
				stuff = "^" + stuff[1:]
			} else if len(stuff) > 0 && stuff[0] == '^' {
				stuff = `\` + stuff
			}
			sb.WriteByte('[')
			sb.WriteString(stuff)
			sb.WriteByte(']')
		default:
			sb.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	sb.WriteString("$")
	return sb.String()
}

// selectPath walks a dotted path such as ".spec" or ".spec.versions[0]" into
// a parsed YAML document.
func selectPath(document any, path string) (any, error) {
	if !strings.HasPrefix(path, ".") || path == "." {
		return nil, githubSourceErrorf("path must start with a field selector such as '.spec'")
	}
	segmentPattern := regexp.MustCompile(`^(?P<field>[^\[\]]+)(?:\[(?P<index>\d+)\])?$`)

	value := document
	for segment := range strings.SplitSeq(strings.TrimPrefix(path, "."), ".") {
		match := segmentPattern.FindStringSubmatch(segment)
		if match == nil {
			return nil, githubSourceErrorf("invalid definition path segment: %q", segment)
		}
		field, indexStr := match[1], match[2]

		mapping, ok := value.(map[string]any)
		if !ok {
			return nil, githubSourceErrorf("definition path %q does not exist", path)
		}
		next, ok := mapping[field]
		if !ok {
			return nil, githubSourceErrorf("definition path %q does not exist", path)
		}
		value = next

		if indexStr != "" {
			index, _ := strconv.Atoi(indexStr)
			list, ok := value.([]any)
			if !ok || index >= len(list) {
				return nil, githubSourceErrorf("definition path %q does not exist", path)
			}
			value = list[index]
		}
	}
	return value, nil
}
