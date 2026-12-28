package crossplanepack

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPack_RegisterAndCall(t *testing.T) {
	fakeGitHub := newFakeGitHub(t)
	defer fakeGitHub.Close()

	pack := New(Options{})
	// Point the pack's internal GitHub client at the fake server rather than
	// the real API, mirroring how newTestClient does it in isolation.
	pack.github = NewGitHubSourceClient(GitHubSourceOptions{BaseURL: fakeGitHub.URL})
	pack.tools = NewProviderCRDTools(pack.github, ProviderCRDToolsOptions{})

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v0.0.0"}, nil)
	if err := pack.Register(context.Background(), server); err != nil {
		t.Fatalf("Register: %v", err)
	}

	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	ctx := context.Background()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	defer clientSession.Close()

	res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "provider_crd_search",
		Arguments: map[string]any{
			"provider_name":    "provider-aws",
			"provider_version": "v0.48.0",
			"crd_search_term":  "*Bucket*",
		},
	})
	if err != nil {
		t.Fatalf("CallTool provider_crd_search: %v", err)
	}
	if res.IsError {
		t.Fatalf("provider_crd_search returned an error result: %+v", res.Content)
	}

	out, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent = %T, want map[string]any", res.StructuredContent)
	}
	if out["crd_search_term"] != "*Bucket*" {
		t.Errorf("crd_search_term = %v, want the embedded providerCRDArgs field to have flattened correctly", out["crd_search_term"])
	}
	crds, ok := out["crds"].([]any)
	if !ok || len(crds) != 1 {
		t.Fatalf("crds = %+v, want one match", out["crds"])
	}
}
