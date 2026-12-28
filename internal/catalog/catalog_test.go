package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var testBundle = Bundle{Name: "xp", Dir: "../../testdata/catalog"}

func TestLoad(t *testing.T) {
	c, err := Load(testBundle)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// index.md and log.md are reserved, not concepts.
	if c.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", c.Len())
	}
	if len(c.Warnings) != 0 {
		t.Errorf("Warnings = %v, want none", c.Warnings)
	}

	doc, ok := c.Get("xp/compositions")
	if !ok {
		t.Fatalf("Get(xp/compositions) not found")
	}
	if doc.Type != "api" || doc.Title != "Compositions" || doc.Description == "" {
		t.Errorf("doc = %+v, want type api, title Compositions, a description", doc)
	}
	if len(doc.Tags) != 2 {
		t.Errorf("Tags = %v, want 2", doc.Tags)
	}
	if len(doc.Sources) != 1 || doc.Sources[0].ID != "crossplane-docs" || doc.Sources[0].Resource == "" {
		t.Errorf("Sources = %+v, want one source crossplane-docs with a resource", doc.Sources)
	}

	if _, ok := c.Get("xp/functions/overview"); !ok {
		t.Error("Get(xp/functions/overview) not found")
	}
}

func TestLoad_InvalidBundles(t *testing.T) {
	for _, bundles := range [][]Bundle{
		{{Name: "", Dir: testBundle.Dir}},
		{{Name: "a/b", Dir: testBundle.Dir}},
		{{Name: "xp", Dir: testBundle.Dir}, {Name: "xp", Dir: testBundle.Dir}},
	} {
		if _, err := Load(bundles...); err == nil {
			t.Errorf("Load(%+v) succeeded, want error", bundles)
		}
	}
}

func TestLoad_InvalidFrontmatterIsWarning(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.md"), []byte("---\ntags: [unclosed\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "untyped.md"), []byte("---\ntitle: Untyped\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(Bundle{Name: "b", Dir: dir})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Len() != 2 || len(c.Warnings) != 2 {
		t.Fatalf("Len() = %d, Warnings = %v; want 2 docs and 2 warnings", c.Len(), c.Warnings)
	}
	if doc, _ := c.Get("b/bad"); doc.Title != "bad" {
		t.Errorf("Title = %q, want filename fallback %q", doc.Title, "bad")
	}
}

func TestSearch(t *testing.T) {
	c, err := Load(testBundle)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	results := c.Search("pipeline")
	if len(results) != 2 {
		t.Fatalf("Search(pipeline) = %d results, want 2", len(results))
	}
	// "Composition" appears in the title of compositions, so it should outrank
	// matches elsewhere.
	results = c.Search("composition")
	if len(results) == 0 || results[0].ID != "xp/compositions" {
		t.Fatalf("Search(composition) top result = %+v, want xp/compositions first", results)
	}
}

func TestLinks(t *testing.T) {
	c, err := Load(testBundle)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Relative link, code-fence link ignored.
	out, in, ok := c.Links("xp/compositions")
	if !ok {
		t.Fatal("Links(xp/compositions) not found")
	}
	if !slices.Equal(out, []string{"xp/functions/overview"}) {
		t.Errorf("outgoing = %v, want [xp/functions/overview]", out)
	}
	if !slices.Equal(in, []string{"xp/functions/overview"}) {
		t.Errorf("incoming = %v, want [xp/functions/overview]", in)
	}

	// Bundle-absolute link with anchor; broken and external links dropped.
	out, _, _ = c.Links("xp/functions/overview")
	if !slices.Equal(out, []string{"xp/compositions"}) {
		t.Errorf("outgoing = %v, want [xp/compositions]", out)
	}
}

func TestLinkID(t *testing.T) {
	cases := []struct {
		doc, target, want string
		ok                bool
	}{
		{"a/b.md", "c.md", "x/a/c", true},
		{"a/b.md", "../c.md", "x/c", true},
		{"a/b.md", "/d/e.md#frag", "x/d/e", true},
		{"a/b.md", "../../escape.md", "", false},
		{"a/b.md", "https://example.com/x.md", "", false},
		{"a/b.md", "#local", "", false},
		{"a/b.md", "dir/", "", false},
	}
	for _, tc := range cases {
		got, ok := linkID("x", tc.doc, tc.target)
		if got != tc.want || ok != tc.ok {
			t.Errorf("linkID(%q, %q) = %q, %v; want %q, %v", tc.doc, tc.target, got, ok, tc.want, tc.ok)
		}
	}
}

func TestLoad_SymlinkOutsideCatalog(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "escape.md")); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(Bundle{Name: "b", Dir: dir}); err == nil {
		t.Fatal("Load succeeded, want error for symlink escaping the catalog")
	}
}

// Mirrors kubelet's ConfigMap volume layout: real files live in a hidden
// timestamped dir, exposed through ..data and per-key symlinks.
func TestLoad_ConfigMapLayout(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "..2026_10_05_12_00_00.123"), 0o750); err != nil {
		t.Fatal(err)
	}
	doc := "---\ntype: concept\ntitle: Doc\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "..2026_10_05_12_00_00.123", "doc.md"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..2026_10_05_12_00_00.123", filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..data", "doc.md"), filepath.Join(dir, "doc.md")); err != nil {
		t.Fatal(err)
	}

	c, err := Load(Bundle{Name: "bundle", Dir: dir})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", c.Len())
	}
	if _, ok := c.Get("bundle/doc"); !ok {
		t.Fatal("Get(bundle/doc) not found")
	}
}
