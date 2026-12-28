package catalog

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// bundleName keeps bundle names usable as the first id path segment.
var bundleName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// reserved holds OKF filenames that are not concept documents (OKF v0.2 §3.1).
var reserved = map[string]bool{"index.md": true, "log.md": true}

// Bundle is a named directory tree of OKF concept documents.
type Bundle struct {
	Name string
	Dir  string
}

// Doc is a single OKF concept document.
type Doc struct {
	// ID is "<bundle>/<path without .md>", using forward slashes.
	ID          string
	Bundle      string
	Path        string // slash-separated path relative to the bundle root
	Type        string
	Title       string
	Description string
	Resource    string
	Tags        []string
	Sources     []Source
	Body        string
	Meta        map[string]any // full frontmatter, for fields not modeled above

	links []string // ids of linked documents, resolved but not yet checked for existence
}

// Catalog is an in-memory index of OKF documents loaded from one or more bundles.
type Catalog struct {
	docs map[string]*Doc
	// ids preserves load order for deterministic listing/search results.
	ids []string

	outgoing map[string][]string
	incoming map[string][]string

	// Warnings lists non-fatal problems, e.g. documents with invalid frontmatter.
	Warnings []string
}

// Load reads every bundle and links documents across them.
func Load(bundles ...Bundle) (*Catalog, error) {
	c := &Catalog{
		docs:     map[string]*Doc{},
		outgoing: map[string][]string{},
		incoming: map[string][]string{},
	}

	seen := map[string]bool{}
	for _, b := range bundles {
		if !bundleName.MatchString(b.Name) {
			return nil, fmt.Errorf("invalid bundle name %q", b.Name)
		}
		if seen[b.Name] {
			return nil, fmt.Errorf("duplicate bundle name %q", b.Name)
		}
		seen[b.Name] = true

		if err := c.loadBundle(b); err != nil {
			return nil, fmt.Errorf("bundle %s: %w", b.Name, err)
		}
	}

	c.resolveLinks()
	return c, nil
}

func (c *Catalog) loadBundle(b Bundle) error {
	// os.Root confines reads to the bundle, so symlinks cannot escape it.
	root, err := os.OpenRoot(b.Dir)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer root.Close()
	fsys := root.FS()

	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Skip hidden entries, e.g. .git or kubelet's ..<timestamp> dir in ConfigMap volumes.
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if d.IsDir() || !strings.HasSuffix(name, ".md") || reserved[name] {
			return nil
		}

		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		c.add(b.Name, p, string(raw))
		return nil
	})
}

func (c *Catalog) add(bundle, p, raw string) {
	id := bundle + "/" + strings.TrimSuffix(p, path.Ext(p))

	fm, body, meta, err := parseDocument(raw)
	if err != nil {
		// Keep the document searchable rather than failing the whole catalog.
		c.Warnings = append(c.Warnings, fmt.Sprintf("%s: %v", id, err))
		body = raw
	} else if fm.Type == "" {
		c.Warnings = append(c.Warnings, fmt.Sprintf("%s: missing required frontmatter key type", id))
	}

	title := fm.Title
	if title == "" {
		title = strings.TrimSuffix(path.Base(p), path.Ext(p))
	}

	c.docs[id] = &Doc{
		ID:          id,
		Bundle:      bundle,
		Path:        p,
		Type:        fm.Type,
		Title:       title,
		Description: fm.Description,
		Resource:    fm.Resource,
		Tags:        fm.Tags,
		Sources:     fm.Sources,
		Body:        body,
		Meta:        meta,
		links:       extractLinks(bundle, p, body),
	}
	c.ids = append(c.ids, id)
}

// resolveLinks keeps links to existing documents and builds both directions.
func (c *Catalog) resolveLinks() {
	for _, id := range c.ids {
		seen := map[string]bool{}
		for _, target := range c.docs[id].links {
			if target == id || seen[target] {
				continue
			}
			if _, ok := c.docs[target]; !ok {
				continue
			}
			seen[target] = true
			c.outgoing[id] = append(c.outgoing[id], target)
			c.incoming[target] = append(c.incoming[target], id)
		}
		c.docs[id].links = nil
	}
}

// Len returns the number of documents in the catalog.
func (c *Catalog) Len() int {
	return len(c.ids)
}
