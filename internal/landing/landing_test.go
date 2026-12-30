package landing

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
	h := Handler(Info{
		Name:    "okf-mcp",
		Version: "v1.2.3",
		Packs:   []string{"okf", "crossplane"},
		Bundles: []Bundle{
			{Name: "crossplane", Repo: "https://github.com/o/r.git", Subdir: "catalog", Ref: "15c708624a0a017be48a80ca690c76f3adac2fd5"},
			{Name: "<local>", Repo: "/bundles/local"},
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "mcp.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status %d, content type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{
		"v1.2.3", "https://mcp.example.com/mcp", "https://github.com/o/r.git", "catalog", `title="15c708624a0a017be48a80ca690c76f3adac2fd5">15c708624a0a<`,
		"/bundles/local", "local directory", "crossplane-v2-okf@pflege-de-labs-okf-mcp",
		"&lt;local&gt;", // names are escaped
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestEndpoint(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "localhost:8000"
	if got := endpoint(req); got != "http://localhost:8000/mcp" {
		t.Errorf("endpoint = %q", got)
	}
	req.Header.Set("X-Forwarded-Proto", "javascript")
	if got := endpoint(req); got != "http://localhost:8000/mcp" {
		t.Errorf("endpoint with bogus proto = %q", got)
	}
}
