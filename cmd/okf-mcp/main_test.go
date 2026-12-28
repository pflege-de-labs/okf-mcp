package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServerStdio_OKFSearch(t *testing.T) {
	bin := buildBinary(t)

	catalogPath, err := filepath.Abs("../../testdata/catalog")
	if err != nil {
		t.Fatal(err)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "okf-mcp-test", Version: "v0.0.0"}, nil)
	transport := &mcp.CommandTransport{
		Command: exec.Command(bin, "--transport=stdio", "--packs=okf", "--bundle=a="+catalogPath, "--bundle=b="+catalogPath),
	}

	ctx := context.Background()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "okf_search",
		Arguments: map[string]any{"query": "pipeline"},
	})
	if err != nil {
		t.Fatalf("CallTool okf_search: %v", err)
	}
	if res.IsError {
		t.Fatalf("okf_search returned an error result: %+v", res.Content)
	}

	out, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T, want map[string]any", res.StructuredContent)
	}
	results, ok := out["results"].([]any)
	// Two matching concepts per bundle.
	if !ok || len(results) != 4 {
		t.Fatalf("results = %+v, want 4 entries", out["results"])
	}
	if out["total"] != float64(4) {
		t.Fatalf("total = %v, want 4", out["total"])
	}

	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "okf_search",
		Arguments: map[string]any{"query": "pipeline", "limit": 1},
	})
	if err != nil {
		t.Fatalf("CallTool okf_search with limit: %v", err)
	}
	out, _ = res.StructuredContent.(map[string]any)
	results, _ = out["results"].([]any)
	if len(results) != 1 || out["total"] != float64(4) {
		t.Fatalf("limited search = %+v, want 1 result and total 4", out)
	}
}

func TestServerStdio_DefaultPacksExposeCrossplaneTools(t *testing.T) {
	bin := buildBinary(t)

	// serve is the default subcommand, so both forms must work.
	for _, args := range [][]string{
		{"--transport=stdio"},
		{"serve", "--transport=stdio"},
	} {
		client := mcp.NewClient(&mcp.Implementation{Name: "okf-mcp-test", Version: "v0.0.0"}, nil)
		transport := &mcp.CommandTransport{Command: exec.Command(bin, args...)}

		ctx := context.Background()
		session, err := client.Connect(ctx, transport, nil)
		if err != nil {
			t.Fatalf("Connect(%v): %v", args, err)
		}

		res, err := session.ListTools(ctx, nil)
		if err != nil {
			t.Fatalf("ListTools(%v): %v", args, err)
		}

		var names []string
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		for _, want := range []string{"get_versions", "provider_crd_search", "provider_crd_get_definition", "provider_crd_get_examples", "provider_crd_get_terraform_docs"} {
			if !slices.Contains(names, want) {
				t.Errorf("ListTools(%v) = %v, missing %q", args, names, want)
			}
		}
		session.Close()
	}
}

func TestServer_OKFPackRequiresBundle(t *testing.T) {
	bin := buildBinary(t)
	out, err := exec.Command(bin, "--transport=stdio", "--packs=okf").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "requires at least one --bundle") {
		t.Fatalf("err = %v, output = %q; want bundle requirement error", err, out)
	}
}

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "okf-mcp")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}
