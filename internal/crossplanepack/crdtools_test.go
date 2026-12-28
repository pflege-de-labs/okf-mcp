package crossplanepack

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCRDName(t *testing.T) {
	cases := []struct {
		name                             string
		wantGroup, wantVersion, wantKind string
		wantErr                          bool
	}{
		{name: "Bucket", wantKind: "Bucket"},
		{name: "s3.aws.example.org/Bucket", wantGroup: "s3.aws.example.org", wantKind: "Bucket"},
		{name: "s3.aws.example.org/v1/Bucket", wantGroup: "s3.aws.example.org", wantVersion: "v1", wantKind: "Bucket"},
		{name: "a/b/c/d", wantErr: true},
		{name: "  ", wantErr: true},
		{
			name:        "apiVersion: s3.aws.example.org/v1\nkind: Bucket\n",
			wantGroup:   "s3.aws.example.org",
			wantVersion: "v1",
			wantKind:    "Bucket",
		},
	}
	for _, tc := range cases {
		group, version, kind, err := parseCRDName(tc.name)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseCRDName(%q) = %q/%q/%q, want error", tc.name, group, version, kind)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseCRDName(%q) error: %v", tc.name, err)
			continue
		}
		if group != tc.wantGroup || version != tc.wantVersion || kind != tc.wantKind {
			t.Errorf("parseCRDName(%q) = %q/%q/%q, want %q/%q/%q", tc.name, group, version, kind, tc.wantGroup, tc.wantVersion, tc.wantKind)
		}
	}
}

// fakeCatalog is a minimal sourceCatalog for testing ProviderCRDTools
// without a real GitHubSourceClient.
type fakeCatalog struct {
	resources []ResourceSummary
	provider  string
	version   string

	definition string
}

func (f *fakeCatalog) SearchResources(_ context.Context, _, pattern, _ string, _ int) (SearchResourcesResult, error) {
	var matches []ResourceSummary
	for _, r := range f.resources {
		if resourceMatches(resource{Group: r.Group, Kind: r.Kind, Versions: r.Versions, StorageVersion: r.StorageVersion, Scope: r.Scope}, pattern) {
			matches = append(matches, r)
		}
	}
	return SearchResourcesResult{
		Provider:  f.provider,
		Version:   f.version,
		Pattern:   pattern,
		Count:     len(matches),
		Resources: matches,
	}, nil
}

func (f *fakeCatalog) GetDefinitions(_ context.Context, _, _, _, _ string) (DefinitionsResult, error) {
	return DefinitionsResult{Provider: f.provider, Version: f.version, DefinitionFormat: "yaml", Definition: f.definition}, nil
}

func bucketCatalog() *fakeCatalog {
	return &fakeCatalog{
		provider: "crossplane-contrib/provider-aws",
		version:  "v0.48.0",
		resources: []ResourceSummary{
			{Group: "s3.aws.example.org", Kind: "Bucket", Versions: []string{"v1beta1", "v1"}, StorageVersion: "v1", Scope: "Cluster"},
			{Group: "iam.aws.example.org", Kind: "Role", Versions: []string{"v1"}, StorageVersion: "v1", Scope: "Cluster"},
		},
		definition: "kind: CustomResourceDefinition\nspec:\n  group: s3.aws.example.org\n",
	}
}

func TestSearch(t *testing.T) {
	tools := NewProviderCRDTools(bucketCatalog(), ProviderCRDToolsOptions{})
	out, err := tools.Search(context.Background(), "provider-aws", "v0.48.0", "*Bucket*")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Count != 1 || out.CRDs[0].Kind != "Bucket" {
		t.Fatalf("Search = %+v, want one Bucket", out)
	}
}

func TestGetDefinition(t *testing.T) {
	tools := NewProviderCRDTools(bucketCatalog(), ProviderCRDToolsOptions{})
	out, err := tools.GetDefinition(context.Background(), "provider-aws", "v0.48.0", "Bucket", "")
	if err != nil {
		t.Fatalf("GetDefinition: %v", err)
	}
	if out.CRD.Kind != "Bucket" || !strings.Contains(out.Definition, "CustomResourceDefinition") {
		t.Fatalf("GetDefinition = %+v", out)
	}
}

func TestResolveResource_Ambiguous(t *testing.T) {
	catalog := bucketCatalog()
	catalog.resources = append(catalog.resources, ResourceSummary{Group: "other.aws.example.org", Kind: "Bucket", Versions: []string{"v1"}, Scope: "Cluster"})
	tools := NewProviderCRDTools(catalog, ProviderCRDToolsOptions{})

	_, err := tools.GetDefinition(context.Background(), "provider-aws", "v0.48.0", "Bucket", "")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("GetDefinition error = %v, want ambiguous", err)
	}
}

func TestResolveResource_NotFound(t *testing.T) {
	tools := NewProviderCRDTools(bucketCatalog(), ProviderCRDToolsOptions{})
	_, err := tools.GetDefinition(context.Background(), "provider-aws", "v0.48.0", "DoesNotExist", "")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("GetDefinition error = %v, want not found", err)
	}
}

const testMakefile = `
export TERRAFORM_PROVIDER_SOURCE = hashicorp/aws
TERRAFORM_PROVIDER_REPO := https://github.com/hashicorp/terraform-provider-aws.git
TERRAFORM_PROVIDER_VERSION ?= 5.31.0
TERRAFORM_DOCS_PATH = website/docs/r
`

const testController = `
func Setup(mgr ctrl.Manager, o tjcontroller.Options) error {
	o.Provider.Resources["aws_s3_bucket"] = resource
}
`

func TestGetTerraformDocs(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/crossplane-contrib/provider-aws/v0.48.0/Makefile", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, testMakefile)
	})
	mux.HandleFunc("/crossplane-contrib/provider-aws/v0.48.0/internal/controller/cluster/s3/bucket/zz_controller.go", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, testController)
	})
	mux.HandleFunc("/hashicorp/terraform-provider-aws/v5.31.0/website/docs/r/s3_bucket.html.markdown", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "# aws_s3_bucket")
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	tools := NewProviderCRDTools(bucketCatalog(), ProviderCRDToolsOptions{GitHubRawURL: server.URL})
	out, err := tools.GetTerraformDocs(context.Background(), "provider-aws", "v0.48.0", "Bucket")
	if err != nil {
		t.Fatalf("GetTerraformDocs: %v", err)
	}
	if out.TerraformResourceName != "aws_s3_bucket" {
		t.Errorf("TerraformResourceName = %q, want aws_s3_bucket", out.TerraformResourceName)
	}
	if out.Repository != "hashicorp/terraform-provider-aws" {
		t.Errorf("Repository = %q", out.Repository)
	}
	if out.Content != "# aws_s3_bucket" {
		t.Errorf("Content = %q", out.Content)
	}
}

func TestGetExamples_Candidates(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/crossplane-contrib/provider-aws/v0.48.0/examples-generated/cluster/s3/v1/bucket.yaml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "apiVersion: s3.aws.example.org/v1\nkind: Bucket\n")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	tools := NewProviderCRDTools(bucketCatalog(), ProviderCRDToolsOptions{GitHubRawURL: server.URL})
	out, err := tools.GetExamples(context.Background(), "provider-aws", "v0.48.0", "Bucket")
	if err != nil {
		t.Fatalf("GetExamples: %v", err)
	}
	if len(out.Examples) != 1 || !out.Examples[0].Generated {
		t.Fatalf("GetExamples = %+v, want one generated example", out.Examples)
	}
}
