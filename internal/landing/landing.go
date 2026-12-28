// Package landing serves the HTML info page at the root of the http transport:
// hosted OKF bundles and how to connect a client.
package landing

import (
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"
)

//go:embed landing.html
var page string

var tmpl = template.Must(template.New("landing").Parse(page))

// Bundle is one hosted OKF bundle as shown on the page.
type Bundle struct {
	Name   string
	Repo   string // repository URL, or the local directory
	Subdir string
	Ref    string // empty for local directories
}

// ShortRef abbreviates full commit hashes like git does.
func (b Bundle) ShortRef() string {
	if len(b.Ref) == 40 {
		return b.Ref[:12]
	}
	return b.Ref
}

// Info is the server state the page shows.
type Info struct {
	Name    string
	Version string
	Packs   []string
	Bundles []Bundle
}

type view struct {
	Info
	Endpoint string
}

// Handler renders info, with the MCP endpoint URL derived from each request.
func Handler(info Info, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := tmpl.Execute(w, view{Info: info, Endpoint: endpoint(r)}); err != nil {
			logger.Warn("render landing page", "error", err)
		}
	})
}

// endpoint prefers X-Forwarded-Proto because TLS usually ends at the gateway.
func endpoint(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
		scheme = p
	}
	return scheme + "://" + r.Host + "/mcp"
}
