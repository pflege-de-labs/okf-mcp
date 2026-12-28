package crossplanepack

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testCRDYAML = `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: buckets.s3.aws.example.org
spec:
  group: s3.aws.example.org
  scope: Cluster
  names:
    kind: Bucket
  versions:
    - name: v1beta1
      served: true
      storage: false
    - name: v1
      served: true
      storage: true
`

// newFakeGitHub serves the minimal subset of the GitHub REST API that
// GitHubSourceClient uses, backed by one repository with one CRD.
func newFakeGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("/repos/crossplane-contrib/provider-aws/tags", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" && r.URL.Query().Get("page") != "" {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"name": "v0.48.0", "commit": map[string]string{"sha": "aaa"}},
			{"name": "v0.47.0", "commit": map[string]string{"sha": "bbb"}},
			{"name": "v0.49.0-rc.1", "commit": map[string]string{"sha": "ccc"}},
		})
	})

	mux.HandleFunc("/repos/crossplane-contrib/provider-aws/git/trees/v0.48.0", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tree": []map[string]any{
				{"path": "package/crds/s3.aws.example.org_buckets.yaml", "type": "blob"},
				{"path": "package/crds/README.md", "type": "blob"},
			},
		})
	})

	mux.HandleFunc("/repos/crossplane-contrib/provider-aws/contents/package/crds/s3.aws.example.org_buckets.yaml", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content":  base64.StdEncoding.EncodeToString([]byte(testCRDYAML)),
			"encoding": "base64",
		})
	})

	return httptest.NewServer(mux)
}

func newTestClient(t *testing.T) *GitHubSourceClient {
	t.Helper()
	server := newFakeGitHub(t)
	t.Cleanup(server.Close)
	return NewGitHubSourceClient(GitHubSourceOptions{BaseURL: server.URL})
}

func TestResolveSource(t *testing.T) {
	c := newTestClient(t)

	cases := []struct {
		name    string
		want    string
		wantErr bool
	}{
		{name: "upbound/provider-aws", want: "crossplane-contrib/provider-upjet-aws"},
		{name: "provider-aws", want: "crossplane-contrib/provider-aws"},
		{name: "xpkg.upbound.io/upbound/provider-gcp:v1.2.3", want: "crossplane-contrib/provider-upjet-gcp"},
		{name: "crossplane-contrib/provider-aws", want: "crossplane-contrib/provider-aws"},
		{name: "upbound/provider-unmapped", wantErr: true},
	}
	for _, tc := range cases {
		got, err := c.ResolveSource(tc.name)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ResolveSource(%q) = %v, want error", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ResolveSource(%q) error: %v", tc.name, err)
			continue
		}
		if got.Repository != tc.want {
			t.Errorf("ResolveSource(%q) = %q, want %q", tc.name, got.Repository, tc.want)
		}
	}
}

func TestGetVersions(t *testing.T) {
	c := newTestClient(t)
	result, err := c.GetVersions(context.Background(), "provider-aws")
	if err != nil {
		t.Fatalf("GetVersions: %v", err)
	}
	if result.Versions.Latest != "v0.48.0" {
		t.Errorf("Latest = %q, want v0.48.0", result.Versions.Latest)
	}
	if result.Versions.StableCount != 2 {
		t.Errorf("StableCount = %d, want 2 (prerelease excluded)", result.Versions.StableCount)
	}
	if result.Versions.TagCount != 3 {
		t.Errorf("TagCount = %d, want 3", result.Versions.TagCount)
	}
}

func TestSearchResourcesAndGetDefinitions(t *testing.T) {
	c := newTestClient(t)
	ctx := context.Background()

	search, err := c.SearchResources(ctx, "provider-aws", "*Bucket*", "v0.48.0", 100)
	if err != nil {
		t.Fatalf("SearchResources: %v", err)
	}
	if search.Count != 1 || search.Resources[0].Kind != "Bucket" {
		t.Fatalf("SearchResources = %+v, want one Bucket match", search)
	}
	if search.Resources[0].StorageVersion != "v1" {
		t.Errorf("StorageVersion = %q, want v1", search.Resources[0].StorageVersion)
	}

	def, err := c.GetDefinitions(ctx, "provider-aws", "s3.aws.example.org/Bucket", "v0.48.0", "")
	if err != nil {
		t.Fatalf("GetDefinitions: %v", err)
	}
	if !strings.Contains(def.Definition, "kind: Bucket") {
		t.Errorf("Definition missing expected content: %s", def.Definition)
	}

	scoped, err := c.GetDefinitions(ctx, "provider-aws", "s3.aws.example.org/Bucket", "v0.48.0", ".spec.group")
	if err != nil {
		t.Fatalf("GetDefinitions with path: %v", err)
	}
	if strings.TrimSpace(scoped.Definition) != "s3.aws.example.org" {
		t.Errorf("scoped Definition = %q, want s3.aws.example.org", scoped.Definition)
	}
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, s string
		want       bool
	}{
		{"*bucket*", "s3.aws.example.org/Bucket", true},
		{"Bucket", "bucket", true},
		{"Bucket.s3*", "Bucket.s3.aws.example.org", true},
		{"Bucket", "BucketPolicy", false},
	}
	for _, tc := range cases {
		if got := globMatch(tc.pattern, tc.s); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.pattern, tc.s, got, tc.want)
		}
	}
}
