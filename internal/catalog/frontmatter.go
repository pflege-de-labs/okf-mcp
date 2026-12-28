// Package catalog loads Open Knowledge Format (OKF) v0.2 bundles: directory
// trees of Markdown concept documents with YAML frontmatter carrying type,
// provenance, and tags, linked to each other through Markdown links.
package catalog

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Source records provenance for a concept, per OKF's "sources" field.
type Source struct {
	ID       string `yaml:"id" json:"id,omitempty"`
	Resource string `yaml:"resource" json:"resource"`
	Title    string `yaml:"title" json:"title,omitempty"`
}

type frontmatter struct {
	Type        string   `yaml:"type"`
	Title       string   `yaml:"title"`
	Description string   `yaml:"description"`
	Resource    string   `yaml:"resource"`
	Tags        []string `yaml:"tags"`
	Sources     []Source `yaml:"sources"`
}

// splitFrontmatter separates a leading "---\n...\n---\n" YAML block from the
// rest of the document. It returns an empty frontmatter string if none is
// present.
func splitFrontmatter(raw string) (fm, body string) {
	const delim = "---"
	if !strings.HasPrefix(raw, delim) {
		return "", raw
	}
	rest := raw[len(delim):]
	end := strings.Index(rest, "\n"+delim)
	if end < 0 {
		return "", raw
	}
	fm = strings.TrimPrefix(rest[:end], "\n")
	body = strings.TrimPrefix(rest[end+1+len(delim):], "\n")
	return fm, body
}

func parseDocument(raw string) (frontmatter, string, map[string]any, error) {
	fmText, body := splitFrontmatter(raw)
	if fmText == "" {
		return frontmatter{}, body, nil, nil
	}

	var fm frontmatter
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		return frontmatter{}, body, nil, fmt.Errorf("parse frontmatter: %w", err)
	}

	meta := map[string]any{}
	if err := yaml.Unmarshal([]byte(fmText), &meta); err != nil {
		return frontmatter{}, body, nil, fmt.Errorf("parse frontmatter as map: %w", err)
	}

	return fm, body, meta, nil
}
