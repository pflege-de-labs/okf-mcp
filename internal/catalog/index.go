package catalog

import (
	"sort"
	"strings"
)

// SearchResult is one match returned by Search.
type SearchResult struct {
	ID          string
	Type        string
	Title       string
	Description string
	Snippet     string
	Score       int
}

// Get returns the document with the given id.
func (c *Catalog) Get(id string) (*Doc, bool) {
	doc, ok := c.docs[id]
	return doc, ok
}

// Links returns the ids of documents that id links to (outgoing) and that
// link to id (incoming). Links to documents outside the catalog are dropped.
func (c *Catalog) Links(id string) (outgoing, incoming []string, ok bool) {
	if _, ok := c.docs[id]; !ok {
		return nil, nil, false
	}
	return c.outgoing[id], c.incoming[id], true
}

// Search does a case-insensitive token match over document titles,
// descriptions, tags, and bodies, ranking title hits highest.
func (c *Catalog) Search(query string) []SearchResult {
	tokens := strings.Fields(strings.ToLower(query))
	if len(tokens) == 0 {
		return nil
	}

	var results []SearchResult
	for _, id := range c.ids {
		doc := c.docs[id]
		title := strings.ToLower(doc.Title)
		description := strings.ToLower(doc.Description)
		tags := strings.ToLower(strings.Join(doc.Tags, " "))
		body := strings.ToLower(doc.Body)

		score := 0
		for _, tok := range tokens {
			if strings.Contains(title, tok) {
				score += 3
			}
			if strings.Contains(description, tok) || strings.Contains(tags, tok) {
				score += 2
			}
			if strings.Contains(body, tok) {
				score++
			}
		}
		if score == 0 {
			continue
		}

		results = append(results, SearchResult{
			ID:          id,
			Type:        doc.Type,
			Title:       doc.Title,
			Description: doc.Description,
			Snippet:     snippet(doc.Body, tokens[0]),
			Score:       score,
		})
	}

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})
	return results
}

// snippet returns a short excerpt of body around the first occurrence of
// token, for display in search results.
func snippet(body, token string) string {
	const radius = 80
	lower := strings.ToLower(body)
	idx := strings.Index(lower, token)
	if idx < 0 {
		if len(body) > radius {
			return strings.TrimSpace(body[:radius]) + "…"
		}
		return strings.TrimSpace(body)
	}

	start := max(idx-radius, 0)
	end := min(idx+len(token)+radius, len(body))

	out := strings.TrimSpace(body[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(body) {
		out += "…"
	}
	return out
}
